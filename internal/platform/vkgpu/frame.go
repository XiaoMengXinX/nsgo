package vkgpu

import (
	"fmt"
	"runtime"
	"unsafe"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

type frameCtx struct {
	h             *Headless
	slot          *cmdSlot
	recording     bool
	dirtyTransfer bool
	dirtyCompute  bool
	dirtyAccel    bool
	readbacks     []pendingReadback
}

func (fc *frameCtx) ensureCmd() (uintptr, error) {
	if fc.recording {
		return fc.slot.cmd, nil
	}
	slot, err := fc.h.acquireCmdSlot()
	if err != nil {
		return 0, err
	}
	bi := vkCommandBufferBeginInfo{
		sType: vkStructCommandBufferBeginInfo,
		flags: vkCmdBufOneTimeSubmitBit,
	}
	r := int32(vkCall(fc.h.fn.beginCmdBuf, slot.cmd, uintptr(unsafe.Pointer(&bi))))
	runtime.KeepAlive(&bi)
	if r != vkSuccess {
		fc.h.cmdFree = append(fc.h.cmdFree, slot)
		return 0, fmt.Errorf("vkBeginCommandBuffer failed (VkResult %d)", r)
	}
	fc.slot = slot
	fc.recording = true
	return slot.cmd, nil
}

func (fc *frameCtx) markTransferWrite() {
	fc.dirtyTransfer = true
}

func (h *Headless) deferDestroy(fn func()) {
	h.pendingDestroy = append(h.pendingDestroy, fn)
}

func (h *Headless) cmdMemoryBarrier(cmd uintptr, srcStage, dstStage, srcAccess, dstAccess uint32) {
	bar := vkMemoryBarrier{
		sType:         vkStructMemoryBarrier,
		srcAccessMask: srcAccess,
		dstAccessMask: dstAccess,
	}
	vkCall(h.fn.cmdPipelineBar, cmd,
		uintptr(srcStage), uintptr(dstStage), 0,
		1, uintptr(unsafe.Pointer(&bar)),
		0, 0, 0, 0,
	)
	runtime.KeepAlive(&bar)
}

// Submit executes frame on the Vulkan compute queue. All CPU slices referenced
// by ops are copied into staging buffers before Submit returns.
func (h *Headless) Submit(frame driver.GPUFrame) {
	defer func() {
		if frame.OnComplete != nil {
			frame.OnComplete()
		}
	}()

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	if frame.Generation != 0 && frame.Generation != 1 {
		return
	}

	fc := &frameCtx{h: h}

	// Separate readbacks so they execute after any passes/copies in the same frame.
	var deferredReadbacks []driver.GPUResourceOp
	for i := range frame.Ops {
		op := &frame.Ops[i]
		switch op.Kind {
		case driver.GPUOpReadBuffer, driver.GPUOpReadTexture:
			deferredReadbacks = append(deferredReadbacks, *op)
		default:
			h.execResourceOp(fc, op)
		}
	}

	// Execute Copies and AccelOps interleaved with Passes in exact recorded order.
	copyIdx, accelIdx := 0, 0
	runBefore := func(passIdx int) {
		for {
			nextCopy := copyIdx < len(frame.Copies) && (passIdx < 0 || frame.Copies[copyIdx].PassIndex <= passIdx)
			nextAccel := accelIdx < len(frame.AccelOps) && (passIdx < 0 || frame.AccelOps[accelIdx].PassIndex <= passIdx)
			switch {
			case nextCopy && (!nextAccel || copyIdx < frame.AccelOps[accelIdx].AfterCopies):
				h.execCopyOp(fc, &frame.Copies[copyIdx])
				copyIdx++
			case nextAccel:
				h.execAccelOp(fc, &frame.AccelOps[accelIdx])
				accelIdx++
			default:
				return
			}
		}
	}

	for passIdx := range frame.Passes {
		runBefore(passIdx)
		p := &frame.Passes[passIdx]
		if p.IsCompute {
			h.execComputePass(fc, p)
		} else {
			h.execRenderPass(p)
		}
	}
	runBefore(-1)

	for i := range deferredReadbacks {
		op := &deferredReadbacks[i]
		switch op.Kind {
		case driver.GPUOpReadBuffer:
			h.recordReadBuffer(fc, op)
		case driver.GPUOpReadTexture:
			h.recordReadTexture(fc, op)
		}
	}

	// Attach any deferred destructions to this command buffer if we recorded one.
	if fc.recording {
		if len(h.pendingDestroy) > 0 {
			fc.slot.destroys = append(fc.slot.destroys, h.pendingDestroy...)
			h.pendingDestroy = nil
		}
		r := int32(vkCall(h.fn.endCmdBuf, fc.slot.cmd))
		if r != vkSuccess {
			h.fail(driver.GPUErrorFailed, "vkEndCommandBuffer failed (VkResult %d)", r)
			h.cleanupSlotLocked(fc.slot)
			h.cmdFree = append(h.cmdFree, fc.slot)
			return
		}
		si := vkSubmitInfo{
			sType:              vkStructSubmitInfo,
			commandBufferCount: 1,
			pCommandBuffers:    uintptr(unsafe.Pointer(&fc.slot.cmd)),
		}
		r = int32(vkCall(h.fn.queueSubmit, h.queue, 1, uintptr(unsafe.Pointer(&si)), uintptr(fc.slot.fence)))
		runtime.KeepAlive(&si)
		if r != vkSuccess {
			code := driver.GPUErrorFailed
			if r == vkErrorDeviceLost {
				code = driver.GPUErrorDeviceLost
			} else if r == vkErrorOutOfDeviceMemory || r == vkErrorOutOfHostMemory {
				code = driver.GPUErrorOutOfMemory
			}
			h.fail(code, "vkQueueSubmit failed (VkResult %d)", r)
			h.cleanupSlotLocked(fc.slot)
			h.cmdFree = append(h.cmdFree, fc.slot)
			return
		}

		if len(fc.readbacks) > 0 {
			// Wait for this submission so staging readback buffers are coherent and complete.
			if err := h.waitSlotLocked(fc.slot); err != nil {
				h.fail(driver.GPUErrorFailed, "%v", err)
			} else {
				h.deliverReadbacks(fc.readbacks)
			}
			h.cleanupSlotLocked(fc.slot)
			h.cmdFree = append(h.cmdFree, fc.slot)
			h.reclaimCompletedLocked()
		} else {
			h.inFlight = append(h.inFlight, fc.slot)
			// Bound in-flight command buffers to keep staging memory bounded.
			if len(h.inFlight) >= 32 {
				oldest := h.inFlight[0]
				_ = h.waitSlotLocked(oldest)
				h.reclaimCompletedLocked()
			}
		}
	} else {
		if len(fc.readbacks) > 0 {
			// Wait for prior GPU work if a surface or empty readback was requested.
			if len(h.inFlight) > 0 {
				h.waitAllLocked()
			}
			h.deliverReadbacks(fc.readbacks)
		}
		if len(h.pendingDestroy) > 0 && len(h.inFlight) == 0 {
			for _, fn := range h.pendingDestroy {
				fn()
			}
			h.pendingDestroy = nil
		}
	}
}

func (h *Headless) deliverReadbacks(rbs []pendingReadback) {
	if h.emit == nil {
		return
	}
	for _, rb := range rbs {
		ev := &driver.GPUEvent{
			Kind:       driver.GPUEventReadback,
			Generation: 1,
			ReadbackID: rb.id,
			Message:    rb.errMessage,
		}
		switch {
		case rb.errMessage != "":
		case rb.isSurface:
			ev.Pixels = append([]byte(nil), h.surfaceRGBA...)
		case rb.buf != nil && rb.size > 0:
			out := make([]byte, rb.size)
			copy(out, unsafe.Slice((*byte)(unsafe.Add(rb.buf.ptr, rb.offset)), int(rb.size)))
			if rb.swapBGRA {
				for i := 0; i+3 < len(out); i += 4 {
					out[i], out[i+2] = out[i+2], out[i]
				}
			}
			ev.Pixels = out
		default:
			ev.Pixels = []byte{}
		}
		h.emit(ev)
	}
}

func (h *Headless) execResourceOp(fc *frameCtx, op *driver.GPUResourceOp) {
	switch op.Kind {
	case driver.GPUOpCreateBuffer:
		h.createBuffer(fc, op.ID, op.Buffer)
	case driver.GPUOpWriteBuffer:
		h.writeBuffer(fc, op.ID, op.Offset, op.Data)
	case driver.GPUOpDestroyBuffer:
		if b := h.buffers[op.ID]; b != nil {
			h.deferDestroy(func() { h.destroyBufferImmediate(b) })
			delete(h.buffers, op.ID)
		}
	case driver.GPUOpCreateTexture:
		h.createTexture(fc, op.ID, op.Texture)
	case driver.GPUOpWriteTexture:
		h.writeTexture(fc, op)
	case driver.GPUOpDestroyTexture:
		if t := h.textures[op.ID]; t != nil {
			h.deferDestroy(func() { h.destroyTextureImmediate(t) })
			delete(h.textures, op.ID)
		}
	case driver.GPUOpCreateSampler:
		h.createSampler(op.ID, op.Sampler)
	case driver.GPUOpDestroySampler:
		if s := h.samplers[op.ID]; s != 0 {
			h.deferDestroy(func() { vkCall(h.fn.destroySampler, h.device, uintptr(s), 0) })
			delete(h.samplers, op.ID)
		}
	case driver.GPUOpCreateBindGroupLayout:
		h.createBindGroupLayout(op.ID, op.BindGroupLayout)
	case driver.GPUOpDestroyBindGroupLayout:
		if l := h.layouts[op.ID]; l != nil {
			handle := l.handle
			h.deferDestroy(func() {
				if handle != 0 {
					vkCall(h.fn.destroyDescSetLay, h.device, uintptr(handle), 0)
				}
			})
			delete(h.layouts, op.ID)
		}
	case driver.GPUOpCreateBindGroup:
		h.createBindGroup(op.ID, op.BindGroup)
	case driver.GPUOpDestroyBindGroup:
		if g := h.groups[op.ID]; g != nil {
			h.deferDestroy(func() { h.destroyBindGroupImmediate(g) })
			delete(h.groups, op.ID)
		}
	case driver.GPUOpCreateComputePipeline:
		h.createComputePipeline(op.ID, op.ComputePipeline)
	case driver.GPUOpDestroyComputePipeline:
		if p := h.pipelines[op.ID]; p != nil {
			h.deferDestroy(func() { h.destroyComputePipelineImmediate(p) })
			delete(h.pipelines, op.ID)
		}
	case driver.GPUOpCreateBLAS, driver.GPUOpDestroyBLAS, driver.GPUOpCreateTLAS, driver.GPUOpDestroyTLAS:
		h.accelResourceOp(op)
	case driver.GPUOpCreatePipeline:
		h.fail(driver.GPUErrorUnsupported, "render pipelines are not supported on the headless Vulkan compute device")
	case driver.GPUOpDestroyPipeline:
	case driver.GPUOpGenerateMipmaps, driver.GPUOpImportTexture, driver.GPUOpCreateTextureFromSource:
		h.fail(driver.GPUErrorUnsupported, "operation %d is not supported on the headless Vulkan compute device", op.Kind)
	}
}

func (h *Headless) execCopyOp(fc *frameCtx, cp *driver.GPUCopyOp) {
	switch cp.Kind {
	case driver.GPUCopyBufferToBuffer:
		h.copyBufferToBuffer(fc, cp)
	case driver.GPUCopyBufferToTexture:
		h.copyBufferToTexture(fc, cp)
	case driver.GPUCopyTextureToTexture:
		h.copyTextureToTexture(fc, cp)
	}
}

func (h *Headless) execRenderPass(p *driver.GPUPass) {
	// Support simple clear-only surface passes (no draws) for basic ReadSurface compatibility;
	// report ErrUnsupported if actual graphics draws are recorded.
	if len(p.Commands) > 0 {
		for _, c := range p.Commands {
			switch c.Kind {
			case driver.GPUCmdDraw, driver.GPUCmdDrawIndexed, driver.GPUCmdDrawInstanced,
				driver.GPUCmdDrawIndexedInstanced, driver.GPUCmdDrawIndirect, driver.GPUCmdDrawIndexedIndirect:
				h.fail(driver.GPUErrorUnsupported, "graphics render passes are not supported on the headless Vulkan compute device")
				return
			}
		}
	}
	if len(p.ColorAttachments) > 0 && p.ColorAttachments[0].Texture == 0 && p.ColorAttachments[0].LoadOp == driver.GPULoadClear {
		c := uint32(p.ColorAttachments[0].ClearColor)
		r, g, b, a := byte(c>>24), byte(c>>16), byte(c>>8), byte(c)
		for i := 0; i+3 < len(h.surfaceRGBA); i += 4 {
			h.surfaceRGBA[i] = r
			h.surfaceRGBA[i+1] = g
			h.surfaceRGBA[i+2] = b
			h.surfaceRGBA[i+3] = a
		}
	}
}

func (h *Headless) execComputePass(fc *frameCtx, p *driver.GPUPass) {
	cmd, err := fc.ensureCmd()
	if err != nil {
		h.fail(driver.GPUErrorFailed, "BeginComputePass: %v", err)
		return
	}

	type boundGroup struct {
		bg      *vkBindGroup
		offsets []uint32
	}
	var curPipe *vkComputePipeline
	bound := map[uint32]boundGroup{}
	dirtyBind := false

	syncBeforeDispatch := func(indirect bool) {
		var srcStage, srcAccess uint32
		if fc.dirtyTransfer {
			srcStage |= vkStageTransferBit
			srcAccess |= vkAccessTransferWriteBit
		}
		if fc.dirtyCompute {
			srcStage |= vkStageComputeShaderBit
			srcAccess |= vkAccessShaderWriteBit
		}
		if fc.dirtyAccel {
			srcStage |= vkStageAccelerationStructureBuildKHR
			srcAccess |= vkAccessAccelerationStructureWriteKHR
		}
		if srcStage == 0 {
			return
		}
		dstStage := uint32(vkStageComputeShaderBit)
		dstAccess := uint32(vkAccessShaderReadBit | vkAccessShaderWriteBit | vkAccessUniformReadBit)
		if h.hasRayQuery {
			dstAccess |= vkAccessAccelerationStructureReadKHR
		}
		if indirect {
			dstStage |= vkStageDrawIndirectBit
			dstAccess |= vkAccessIndirectCommandReadBit
		}
		h.cmdMemoryBarrier(cmd, srcStage, dstStage, srcAccess, dstAccess)
		fc.dirtyTransfer = false
		fc.dirtyCompute = false
		fc.dirtyAccel = false
	}

	bindPending := func() error {
		if curPipe == nil {
			return fmt.Errorf("a compute pass dispatches without a compute pipeline")
		}
		if !dirtyBind {
			return nil
		}
		dirtyBind = false
		for slot, bg := range bound {
			if slot >= curPipe.setCount {
				continue
			}
			if err := h.ensureBindGroupCurrent(bg.bg); err != nil {
				return err
			}
			set := bg.bg.set
			var dynPtr uintptr
			dynCnt := uint32(len(bg.offsets))
			if dynCnt > 0 {
				dynPtr = uintptr(unsafe.Pointer(&bg.offsets[0]))
			}
			vkCall(h.fn.cmdBindDescSets, cmd, vkPipelineBindCompute,
				uintptr(curPipe.layout), uintptr(slot), 1, uintptr(unsafe.Pointer(&set)),
				uintptr(dynCnt), dynPtr)
			runtime.KeepAlive(&set)
			runtime.KeepAlive(bg.offsets)
		}
		return nil
	}

	for _, c := range p.Commands {
		switch c.Kind {
		case driver.GPUCmdSetComputePipeline:
			pipe := h.pipelines[c.ID]
			if pipe == nil {
				h.fail(driver.GPUErrorInvalidDescriptor, "a compute pass sets compute pipeline %d, which does not exist", c.ID)
				return
			}
			if curPipe != pipe {
				curPipe = pipe
				vkCall(h.fn.cmdBindPipeline, cmd, vkPipelineBindCompute, uintptr(pipe.pipeline))
				dirtyBind = true
			}

		case driver.GPUCmdSetBindGroup:
			bg := h.groups[c.ID]
			if bg == nil {
				h.fail(driver.GPUErrorInvalidDescriptor, "a compute pass sets bind group %d, which does not exist", c.ID)
				return
			}
			bound[c.Slot] = boundGroup{bg: bg, offsets: c.DynamicOffsets}
			dirtyBind = true

		case driver.GPUCmdDispatch:
			if err := bindPending(); err != nil {
				h.fail(driver.GPUErrorInvalidDescriptor, "%v", err)
				return
			}
			if c.U0 == 0 || c.U1 == 0 || c.U2 == 0 {
				continue
			}
			syncBeforeDispatch(false)
			vkCall(h.fn.cmdDispatch, cmd, uintptr(c.U0), uintptr(c.U1), uintptr(c.U2))
			fc.dirtyCompute = true

		case driver.GPUCmdDispatchIndirect:
			if err := bindPending(); err != nil {
				h.fail(driver.GPUErrorInvalidDescriptor, "%v", err)
				return
			}
			ind := h.buffers[c.ID]
			if ind == nil {
				h.fail(driver.GPUErrorInvalidDescriptor, "a compute pass dispatches indirectly from buffer %d, which does not exist", c.ID)
				return
			}
			if c.Offset%4 != 0 || c.Offset > ind.logicalSize || ind.logicalSize-c.Offset < 12 {
				h.fail(driver.GPUErrorInvalidDescriptor, "indirect dispatch offset %d exceeds buffer %d size %d", c.Offset, c.ID, ind.logicalSize)
				return
			}
			syncBeforeDispatch(true)
			vkCall(h.fn.cmdDispatchInd, cmd, uintptr(ind.handle), uintptr(c.Offset))
			fc.dirtyCompute = true
		}
	}
}
