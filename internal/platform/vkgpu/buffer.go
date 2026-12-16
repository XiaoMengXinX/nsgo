package vkgpu

import (
	"fmt"
	"runtime"
	"unsafe"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

type vkBuffer struct {
	handle      uint64
	mem         uint64
	logicalSize uint64
	allocSize   uint64
	usage       driver.GPUBufferUsage
	deviceAddr  uint64
	hostPtr     unsafe.Pointer // non-nil only if host-visible mapped directly
}

type stagingBuf struct {
	handle     uint64
	mem        uint64
	size       uint64
	used       uint64
	ptr        unsafe.Pointer
	deviceAddr uint64
	cached     bool
	forAccel   bool
}

func (h *Headless) findMemoryType(typeBits uint32, required, preferred, avoid uint32) (uint32, bool) {
	best := -1
	bestScore := -1
	for i := uint32(0); i < h.memProps.memoryTypeCount; i++ {
		if typeBits&(1<<i) == 0 {
			continue
		}
		flags := h.memProps.memoryTypes[i].propertyFlags
		if flags&required != required {
			continue
		}
		score := 0
		if preferred != 0 && flags&preferred == preferred {
			score += 10
		}
		if avoid != 0 && flags&avoid == 0 {
			score += 5
		}
		if score > bestScore {
			bestScore = score
			best = int(i)
		}
	}
	if best < 0 {
		return 0, false
	}
	return uint32(best), true
}

func (h *Headless) createRawBuffer(size uint64, vkUsage uint32, memReq, memPref, memAvoid uint32, needDevAddr, mapPersistent bool) (handle, mem uint64, ptr unsafe.Pointer, devAddr uint64, err error) {
	if size == 0 {
		size = 4
	}
	bci := vkBufferCreateInfo{
		sType:       vkStructBufferCreateInfo,
		size:        size,
		usage:       vkUsage,
		sharingMode: vkSharingModeExclusive,
	}
	r := int32(vkCall(h.fn.createBuffer, h.device, uintptr(unsafe.Pointer(&bci)), 0, uintptr(unsafe.Pointer(&handle))))
	runtime.KeepAlive(&bci)
	if r != vkSuccess || handle == 0 {
		return 0, 0, nil, 0, fmt.Errorf("vkCreateBuffer(%d bytes) failed (VkResult %d)", size, r)
	}

	var req vkMemoryRequirements
	vkCall(h.fn.getBufMemReq, h.device, uintptr(handle), uintptr(unsafe.Pointer(&req)))

	memIdx, ok := h.findMemoryType(req.memoryTypeBits, memReq, memPref, memAvoid)
	if !ok {
		// Fall back without preferred/avoid hints, then to any matching type if required had DEVICE_LOCAL.
		memIdx, ok = h.findMemoryType(req.memoryTypeBits, memReq, 0, 0)
		if !ok && memReq&vkMemDeviceLocalBit != 0 {
			memIdx, ok = h.findMemoryType(req.memoryTypeBits, 0, 0, 0)
		}
	}
	if !ok {
		vkCall(h.fn.destroyBuffer, h.device, uintptr(handle), 0)
		return 0, 0, nil, 0, fmt.Errorf("no matching Vulkan memory type (bits=0x%x req=0x%x)", req.memoryTypeBits, memReq)
	}

	var flagsInfo vkMemoryAllocateFlagsInfo
	mai := vkMemoryAllocateInfo{
		sType:           vkStructMemoryAllocateInfo,
		allocationSize:  req.size,
		memoryTypeIndex: memIdx,
	}
	if needDevAddr {
		flagsInfo = vkMemoryAllocateFlagsInfo{
			sType: vkStructMemoryAllocateFlagsInfo,
			flags: vkMemoryAllocateDeviceAddressBit,
		}
		mai.pNext = uintptr(unsafe.Pointer(&flagsInfo))
	}
	r = int32(vkCall(h.fn.allocMemory, h.device, uintptr(unsafe.Pointer(&mai)), 0, uintptr(unsafe.Pointer(&mem))))
	runtime.KeepAlive(&flagsInfo)
	runtime.KeepAlive(&mai)
	if r != vkSuccess || mem == 0 {
		vkCall(h.fn.destroyBuffer, h.device, uintptr(handle), 0)
		return 0, 0, nil, 0, fmt.Errorf("vkAllocateMemory(%d bytes) failed (VkResult %d)", req.size, r)
	}

	r = int32(vkCall(h.fn.bindBufferMem, h.device, uintptr(handle), uintptr(mem), 0))
	if r != vkSuccess {
		vkCall(h.fn.freeMemory, h.device, uintptr(mem), 0)
		vkCall(h.fn.destroyBuffer, h.device, uintptr(handle), 0)
		return 0, 0, nil, 0, fmt.Errorf("vkBindBufferMemory failed (VkResult %d)", r)
	}

	if mapPersistent {
		r = int32(vkCall(h.fn.mapMemory, h.device, uintptr(mem), 0, uintptr(vkWholeSize), 0, uintptr(unsafe.Pointer(&ptr))))
		if r != vkSuccess || ptr == nil {
			vkCall(h.fn.freeMemory, h.device, uintptr(mem), 0)
			vkCall(h.fn.destroyBuffer, h.device, uintptr(handle), 0)
			return 0, 0, nil, 0, fmt.Errorf("vkMapMemory failed (VkResult %d)", r)
		}
	}

	if needDevAddr && h.fn.getBufDevAddr != 0 {
		ai := vkBufferDeviceAddressInfo{
			sType:  vkStructBufferDeviceAddressInfo,
			buffer: handle,
		}
		devAddr = uint64(vkCall(h.fn.getBufDevAddr, h.device, uintptr(unsafe.Pointer(&ai))))
		runtime.KeepAlive(&ai)
	}
	return handle, mem, ptr, devAddr, nil
}

func (h *Headless) destroyBufferImmediate(b *vkBuffer) {
	if b == nil {
		return
	}
	if b.hostPtr != nil && b.mem != 0 && h.fn.unmapMemory != 0 {
		vkCall(h.fn.unmapMemory, h.device, uintptr(b.mem))
		b.hostPtr = nil
	}
	if b.handle != 0 && h.fn.destroyBuffer != 0 {
		vkCall(h.fn.destroyBuffer, h.device, uintptr(b.handle), 0)
		b.handle = 0
	}
	if b.mem != 0 && h.fn.freeMemory != 0 {
		vkCall(h.fn.freeMemory, h.device, uintptr(b.mem), 0)
		b.mem = 0
	}
}

func (h *Headless) destroyStagingBuf(st *stagingBuf) {
	if st == nil {
		return
	}
	if st.ptr != nil && st.mem != 0 && h.fn.unmapMemory != 0 {
		vkCall(h.fn.unmapMemory, h.device, uintptr(st.mem))
		st.ptr = nil
	}
	if st.handle != 0 && h.fn.destroyBuffer != 0 {
		vkCall(h.fn.destroyBuffer, h.device, uintptr(st.handle), 0)
		st.handle = 0
	}
	if st.mem != 0 && h.fn.freeMemory != 0 {
		vkCall(h.fn.freeMemory, h.device, uintptr(st.mem), 0)
		st.mem = 0
	}
}

const (
	maxStagingPoolCount = 16
	maxStagingPoolBytes = 64 << 20 // 64 MiB
	maxPooledStagingBuf = 16 << 20 // 16 MiB
)

func (h *Headless) recycleStagingBuf(st *stagingBuf) {
	if st == nil {
		return
	}
	if h.closed || st.size > maxPooledStagingBuf || len(h.stagingPool) >= maxStagingPoolCount || h.stagingPoolBytes+st.size > maxStagingPoolBytes {
		h.destroyStagingBuf(st)
		return
	}
	st.used = 0
	h.stagingPool = append(h.stagingPool, st)
	h.stagingPoolBytes += st.size
}

func (h *Headless) takePooledStaging(need uint64, cached, forAccel bool) *stagingBuf {
	bestIdx := -1
	for i, st := range h.stagingPool {
		if st.cached != cached || st.forAccel != forAccel || st.size < need {
			continue
		}
		if bestIdx < 0 || st.size < h.stagingPool[bestIdx].size {
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return nil
	}
	st := h.stagingPool[bestIdx]
	h.stagingPool = append(h.stagingPool[:bestIdx], h.stagingPool[bestIdx+1:]...)
	h.stagingPoolBytes -= st.size
	st.used = 0
	return st
}

func (h *Headless) allocStaging(slot *cmdSlot, size uint64, cached, forAccel bool) (*stagingBuf, uint64, error) {
	align := uint64(16)
	if size == 0 {
		size = 16
	}
	// Try to bump-allocate from an existing upload staging chunk on this slot (not for readbacks).
	if !cached {
		for _, st := range slot.staging {
			if st.cached || st.forAccel != forAccel {
				continue
			}
			off := alignUp64(st.used, align)
			if off+size <= st.size {
				st.used = off + size
				return st, off, nil
			}
		}
	}

	// Reuse a pooled staging buffer if one fits.
	if st := h.takePooledStaging(size, cached, forAccel); st != nil {
		st.used = size
		slot.staging = append(slot.staging, st)
		return st, 0, nil
	}

	// Allocate a new staging buffer (at least 1 MiB for upload chunks to amortize allocations).
	allocSize := size
	if !cached && !forAccel && allocSize < (1<<20) {
		allocSize = 1 << 20
	}
	allocSize = alignUp64(allocSize, 256)

	vkUsage := uint32(vkBufUsageTransferSrcBit | vkBufUsageTransferDstBit)
	if forAccel {
		vkUsage |= vkBufUsageAccelBuildInputReadOnlyBitKHR | vkBufUsageShaderDeviceAddressBit
	}
	req := uint32(vkMemHostVisibleBit | vkMemHostCoherentBit)
	pref := uint32(0)
	if cached {
		pref = vkMemHostCachedBit
	}
	handle, mem, ptr, devAddr, err := h.createRawBuffer(allocSize, vkUsage, req, pref, 0, forAccel, true)
	if err != nil {
		return nil, 0, err
	}
	st := &stagingBuf{
		handle:     handle,
		mem:        mem,
		size:       allocSize,
		used:       size,
		ptr:        ptr,
		deviceAddr: devAddr,
		cached:     cached,
		forAccel:   forAccel,
	}
	slot.staging = append(slot.staging, st)
	return st, 0, nil
}

func (h *Headless) createBuffer(fc *frameCtx, id driver.GPUID, desc *driver.GPUBufferDesc) {
	if desc == nil {
		h.fail(driver.GPUErrorInvalidDescriptor, "CreateBuffer %d: nil descriptor", id)
		return
	}
	if old := h.buffers[id]; old != nil {
		h.deferDestroy(func() { h.destroyBufferImmediate(old) })
		delete(h.buffers, id)
	}
	logicalSize := max(uint64(len(desc.Data)), desc.Size)
	allocSize := alignUp64(max(logicalSize, 4), 4)

	vkUsage := uint32(vkBufUsageTransferSrcBit | vkBufUsageTransferDstBit)
	if desc.Usage&driver.GPUBufferUniform != 0 {
		vkUsage |= vkBufUsageUniformBufferBit
	}
	if desc.Usage&driver.GPUBufferStorage != 0 {
		vkUsage |= vkBufUsageStorageBufferBit
	}
	if desc.Usage&driver.GPUBufferIndirect != 0 {
		vkUsage |= vkBufUsageIndirectBufferBit
	}
	if desc.Usage&driver.GPUBufferVertex != 0 {
		vkUsage |= vkBufUsageVertexBufferBit
	}
	if desc.Usage&driver.GPUBufferIndex != 0 {
		vkUsage |= vkBufUsageIndexBufferBit
	}
	needDevAddr := h.hasRayQuery && (desc.Usage&(driver.GPUBufferVertex|driver.GPUBufferIndex|driver.GPUBufferStorage) != 0)
	if needDevAddr {
		vkUsage |= vkBufUsageAccelBuildInputReadOnlyBitKHR | vkBufUsageShaderDeviceAddressBit
	}

	// Place buffers in pure DEVICE_LOCAL VRAM (avoiding small host-visible BAR heaps)
	// so compute shaders and ray queries run at full GPU memory bandwidth.
	handle, mem, _, devAddr, err := h.createRawBuffer(
		allocSize, vkUsage,
		vkMemDeviceLocalBit, vkMemDeviceLocalBit, vkMemHostVisibleBit,
		needDevAddr, false,
	)
	if err != nil {
		h.fail(driver.GPUErrorOutOfMemory, "CreateBuffer %d: %v", id, err)
		return
	}
	buf := &vkBuffer{
		handle:      handle,
		mem:         mem,
		logicalSize: logicalSize,
		allocSize:   allocSize,
		usage:       desc.Usage,
		deviceAddr:  devAddr,
	}
	h.buffers[id] = buf

	// Zero-initialize buffer and upload any initial data on the GPU queue.
	cmd, err := fc.ensureCmd()
	if err != nil {
		h.fail(driver.GPUErrorFailed, "CreateBuffer %d: %v", id, err)
		return
	}
	if len(desc.Data) == 0 {
		vkCall(h.fn.cmdFillBuffer, cmd, uintptr(buf.handle), 0, uintptr(allocSize), 0)
		fc.markTransferWrite()
		return
	}
	if uint64(len(desc.Data)) < allocSize {
		vkCall(h.fn.cmdFillBuffer, cmd, uintptr(buf.handle), 0, uintptr(allocSize), 0)
		h.cmdMemoryBarrier(cmd, vkStageTransferBit, vkStageTransferBit, vkAccessTransferWriteBit, vkAccessTransferWriteBit)
	}
	h.stageUploadBuffer(fc, buf, 0, desc.Data)
}

func (h *Headless) stageUploadBuffer(fc *frameCtx, buf *vkBuffer, offset uint64, data []byte) {
	if len(data) == 0 {
		return
	}
	cmd, err := fc.ensureCmd()
	if err != nil {
		h.fail(driver.GPUErrorFailed, "WriteBuffer: %v", err)
		return
	}
	if fc.dirtyCompute || fc.dirtyAccel || fc.dirtyTransfer {
		h.cmdMemoryBarrier(cmd,
			vkStageComputeShaderBit|vkStageTransferBit|vkStageAccelerationStructureBuildKHR,
			vkStageTransferBit,
			vkAccessShaderWriteBit|vkAccessTransferWriteBit|vkAccessTransferReadBit|vkAccessAccelerationStructureReadKHR,
			vkAccessTransferWriteBit,
		)
		fc.dirtyCompute = false
		fc.dirtyAccel = false
		fc.dirtyTransfer = false
	}
	st, off, err := h.allocStaging(fc.slot, uint64(len(data)), false, false)
	if err != nil {
		h.fail(driver.GPUErrorOutOfMemory, "WriteBuffer staging: %v", err)
		return
	}
	dst := unsafe.Slice((*byte)(unsafe.Add(st.ptr, off)), len(data))
	copy(dst, data)
	region := vkBufferCopy{
		srcOffset: off,
		dstOffset: offset,
		size:      uint64(len(data)),
	}
	vkCall(h.fn.cmdCopyBuffer, cmd, uintptr(st.handle), uintptr(buf.handle), 1, uintptr(unsafe.Pointer(&region)))
	runtime.KeepAlive(&region)
	fc.markTransferWrite()
}

func (h *Headless) writeBuffer(fc *frameCtx, id driver.GPUID, offset uint64, data []byte) {
	if len(data) == 0 {
		return
	}
	buf := h.buffers[id]
	if buf == nil {
		h.fail(driver.GPUErrorInvalidDescriptor, "WriteBuffer: buffer %d does not exist", id)
		return
	}
	if offset > buf.logicalSize || uint64(len(data)) > buf.logicalSize-offset {
		h.fail(driver.GPUErrorInvalidDescriptor, "WriteBuffer: range [%d, %d) exceeds buffer %d size %d", offset, offset+uint64(len(data)), id, buf.logicalSize)
		return
	}
	h.stageUploadBuffer(fc, buf, offset, data)
}

func (h *Headless) copyBufferToBuffer(fc *frameCtx, cp *driver.GPUCopyOp) {
	if cp.Size == 0 {
		return
	}
	src := h.buffers[cp.SrcID]
	dst := h.buffers[cp.DstID]
	if src == nil || dst == nil {
		h.fail(driver.GPUErrorInvalidDescriptor, "CopyBufferToBuffer: missing buffer src=%d dst=%d", cp.SrcID, cp.DstID)
		return
	}
	if cp.SrcOffset > src.logicalSize || cp.Size > src.logicalSize-cp.SrcOffset ||
		cp.DstOffset > dst.logicalSize || cp.Size > dst.logicalSize-cp.DstOffset {
		h.fail(driver.GPUErrorInvalidDescriptor, "CopyBufferToBuffer: copy range out of bounds")
		return
	}
	cmd, err := fc.ensureCmd()
	if err != nil {
		h.fail(driver.GPUErrorFailed, "CopyBufferToBuffer: %v", err)
		return
	}
	h.cmdMemoryBarrier(cmd,
		vkStageComputeShaderBit|vkStageTransferBit,
		vkStageTransferBit,
		vkAccessShaderWriteBit|vkAccessTransferWriteBit,
		vkAccessTransferReadBit|vkAccessTransferWriteBit,
	)
	region := vkBufferCopy{
		srcOffset: cp.SrcOffset,
		dstOffset: cp.DstOffset,
		size:      cp.Size,
	}
	vkCall(h.fn.cmdCopyBuffer, cmd, uintptr(src.handle), uintptr(dst.handle), 1, uintptr(unsafe.Pointer(&region)))
	runtime.KeepAlive(&region)
	fc.markTransferWrite()
}

type pendingReadback struct {
	id         uint64
	isSurface  bool
	isTexture  bool
	buf        *stagingBuf
	offset     uint64
	size       uint64
	width      uint32
	height     uint32
	bpp        uint32
	swapBGRA   bool
	errMessage string
}

func (h *Headless) recordReadBuffer(fc *frameCtx, op *driver.GPUResourceOp) {
	rb := pendingReadback{id: op.ReadbackID}
	buf := h.buffers[op.ID]
	if buf == nil {
		rb.errMessage = fmt.Sprintf("there is no buffer %d to read", op.ID)
		fc.readbacks = append(fc.readbacks, rb)
		return
	}
	size := op.ReadbackSize
	if size == 0 && op.Offset <= buf.logicalSize {
		size = buf.logicalSize - op.Offset
	}
	if op.Offset > buf.logicalSize || size > buf.logicalSize-op.Offset {
		rb.errMessage = "the buffer readback range is out of bounds"
		fc.readbacks = append(fc.readbacks, rb)
		return
	}
	if size == 0 {
		fc.readbacks = append(fc.readbacks, rb)
		return
	}
	cmd, err := fc.ensureCmd()
	if err != nil {
		rb.errMessage = err.Error()
		fc.readbacks = append(fc.readbacks, rb)
		return
	}
	st, off, err := h.allocStaging(fc.slot, size, true, false)
	if err != nil {
		rb.errMessage = err.Error()
		fc.readbacks = append(fc.readbacks, rb)
		return
	}
	h.cmdMemoryBarrier(cmd,
		vkStageComputeShaderBit|vkStageTransferBit,
		vkStageTransferBit,
		vkAccessShaderWriteBit|vkAccessTransferWriteBit,
		vkAccessTransferReadBit,
	)
	region := vkBufferCopy{
		srcOffset: op.Offset,
		dstOffset: off,
		size:      size,
	}
	vkCall(h.fn.cmdCopyBuffer, cmd, uintptr(buf.handle), uintptr(st.handle), 1, uintptr(unsafe.Pointer(&region)))
	runtime.KeepAlive(&region)
	h.cmdMemoryBarrier(cmd,
		vkStageTransferBit,
		vkStageHostBit,
		vkAccessTransferWriteBit,
		vkAccessHostReadBit,
	)
	rb.buf = st
	rb.offset = off
	rb.size = size
	fc.readbacks = append(fc.readbacks, rb)
}
