package vkgpu

import (
	"encoding/binary"
	"fmt"
	"math"
	"runtime"
	"slices"
	"unsafe"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

type vkAccel struct {
	isTLAS       bool
	flags        driver.GPUAccelBuildFlags
	maxInstances uint32

	handle     uint64 // VkAccelerationStructureKHR
	buf        uint64
	mem        uint64
	bufSize    uint64
	deviceAddr uint64
	gen        uint64
	built      bool

	// Track each instance's BLAS device address to detect swaps during RefitTLAS.
	lastInstBLAS []uint64
}

func (h *Headless) destroyAccelImmediate(a *vkAccel) {
	if a == nil {
		return
	}
	if a.handle != 0 && h.fn.destroyAccelKHR != 0 {
		vkCall(h.fn.destroyAccelKHR, h.device, uintptr(a.handle), 0)
		a.handle = 0
	}
	if a.buf != 0 && h.fn.destroyBuffer != 0 {
		vkCall(h.fn.destroyBuffer, h.device, uintptr(a.buf), 0)
		a.buf = 0
	}
	if a.mem != 0 && h.fn.freeMemory != 0 {
		vkCall(h.fn.freeMemory, h.device, uintptr(a.mem), 0)
		a.mem = 0
	}
	a.bufSize = 0
	a.deviceAddr = 0
	a.built = false
}

func (h *Headless) accelResourceOp(op *driver.GPUResourceOp) {
	switch op.Kind {
	case driver.GPUOpCreateBLAS:
		if !h.hasRayQuery {
			h.fail(driver.GPUErrorUnsupported, "CreateBLAS %d: ray queries are not supported on this device", op.ID)
			return
		}
		if old := h.accels[op.ID]; old != nil {
			h.deferDestroy(func() { h.destroyAccelImmediate(old) })
		}
		var flags driver.GPUAccelBuildFlags
		if op.BLAS != nil {
			flags = op.BLAS.Flags
		}
		h.accels[op.ID] = &vkAccel{isTLAS: false, flags: flags}

	case driver.GPUOpCreateTLAS:
		if !h.hasRayQuery {
			h.fail(driver.GPUErrorUnsupported, "CreateTLAS %d: ray queries are not supported on this device", op.ID)
			return
		}
		if old := h.accels[op.ID]; old != nil {
			h.deferDestroy(func() { h.destroyAccelImmediate(old) })
		}
		var flags driver.GPUAccelBuildFlags
		var maxInst uint32
		if op.TLAS != nil {
			flags = op.TLAS.Flags
			maxInst = op.TLAS.MaxInstances
		}
		h.accels[op.ID] = &vkAccel{isTLAS: true, flags: flags, maxInstances: maxInst}

	case driver.GPUOpDestroyBLAS, driver.GPUOpDestroyTLAS:
		if a := h.accels[op.ID]; a != nil {
			h.deferDestroy(func() { h.destroyAccelImmediate(a) })
			delete(h.accels, op.ID)
		}
	}
}

func vkAccelBuildFlags(f driver.GPUAccelBuildFlags) uint32 {
	var out uint32
	if f&driver.GPUAccelBuildAllowUpdate != 0 {
		out |= vkAccelBuildFlagAllowUpdateKHR
	}
	if f&driver.GPUAccelBuildPreferFastTrace != 0 {
		out |= vkAccelBuildFlagPreferFastTraceKHR
	}
	if f&driver.GPUAccelBuildPreferFastBuild != 0 {
		out |= vkAccelBuildFlagPreferFastBuildKHR
	}
	return out
}

func vkAccelGeomFlags(f driver.GPUAccelGeometryFlags) uint32 {
	var out uint32
	if f&driver.GPUAccelGeometryOpaque != 0 {
		out |= vkGeometryFlagOpaqueKHR
	}
	if f&driver.GPUAccelGeometryNoDuplicateAnyHit != 0 {
		out |= vkGeometryFlagNoDuplicateAnyHitInvokeKHR
	}
	return out
}

func (h *Headless) ensureAccelStorage(a *vkAccel, needSize uint64) (recreated bool, err error) {
	needSize = alignUp64(max(needSize, 256), 256)
	if a.handle != 0 && a.bufSize >= needSize {
		return false, nil
	}
	// Defer destruction of the old AS + buffer so any in-flight work completes first.
	if a.handle != 0 || a.buf != 0 || a.mem != 0 {
		oldH, oldB, oldM := a.handle, a.buf, a.mem
		h.deferDestroy(func() {
			if oldH != 0 {
				vkCall(h.fn.destroyAccelKHR, h.device, uintptr(oldH), 0)
			}
			if oldB != 0 {
				vkCall(h.fn.destroyBuffer, h.device, uintptr(oldB), 0)
			}
			if oldM != 0 {
				vkCall(h.fn.freeMemory, h.device, uintptr(oldM), 0)
			}
		})
		a.handle, a.buf, a.mem, a.bufSize, a.deviceAddr = 0, 0, 0, 0, 0
	}

	buf, mem, _, _, err := h.createRawBuffer(
		needSize,
		vkBufUsageAccelerationStructureStorageKHR|vkBufUsageShaderDeviceAddressBit,
		vkMemDeviceLocalBit, vkMemDeviceLocalBit, vkMemHostVisibleBit,
		true, false,
	)
	if err != nil {
		return false, err
	}

	typ := uint32(vkAccelTypeBottomLevelKHR)
	if a.isTLAS {
		typ = vkAccelTypeTopLevelKHR
	}
	ci := vkAccelCreateInfoKHR{
		sType:  vkStructAccelCreateInfoKHR,
		buffer: buf,
		offset: 0,
		size:   needSize,
		typ:    typ,
	}
	var handle uint64
	r := int32(vkCall(h.fn.createAccelKHR, h.device, uintptr(unsafe.Pointer(&ci)), 0, uintptr(unsafe.Pointer(&handle))))
	runtime.KeepAlive(&ci)
	if r != vkSuccess || handle == 0 {
		vkCall(h.fn.freeMemory, h.device, uintptr(mem), 0)
		vkCall(h.fn.destroyBuffer, h.device, uintptr(buf), 0)
		return false, fmt.Errorf("vkCreateAccelerationStructureKHR failed (VkResult %d)", r)
	}

	dai := vkAccelDeviceAddressInfoKHR{
		sType:                 vkStructAccelDeviceAddressInfoKHR,
		accelerationStructure: handle,
	}
	addr := uint64(vkCall(h.fn.getAccelDevAddr, h.device, uintptr(unsafe.Pointer(&dai))))
	runtime.KeepAlive(&dai)

	a.handle = handle
	a.buf = buf
	a.mem = mem
	a.bufSize = needSize
	a.deviceAddr = addr
	a.gen++
	a.built = false
	return true, nil
}

func (h *Headless) allocAccelScratch(fc *frameCtx, size uint64) (uint64, error) {
	align := uint64(max(h.accelProps.minAccelerationStructureScratchOffsetAlignment, 256))
	need := alignUp64(max(size, 256), align)
	allocSize := need + align
	// Allocate a device-local scratch buffer tied to this command slot's lifetime.
	buf, mem, _, addr, err := h.createRawBuffer(
		allocSize,
		vkBufUsageStorageBufferBit|vkBufUsageShaderDeviceAddressBit,
		vkMemDeviceLocalBit, vkMemDeviceLocalBit, vkMemHostVisibleBit,
		true, false,
	)
	if err != nil {
		return 0, err
	}
	fc.slot.destroys = append(fc.slot.destroys, func() {
		vkCall(h.fn.destroyBuffer, h.device, uintptr(buf), 0)
		vkCall(h.fn.freeMemory, h.device, uintptr(mem), 0)
	})
	return alignUp64(addr, align), nil
}

func (h *Headless) execAccelOp(fc *frameCtx, op *driver.GPUAccelOp) {
	if !h.hasRayQuery {
		h.fail(driver.GPUErrorUnsupported, "acceleration structures are not supported on this Vulkan device")
		return
	}
	a := h.accels[op.ID]
	if a == nil {
		h.fail(driver.GPUErrorInvalidDescriptor, "acceleration structure %d does not exist", op.ID)
		return
	}
	cmd, err := fc.ensureCmd()
	if err != nil {
		h.fail(driver.GPUErrorFailed, "accelOp %d: %v", op.ID, err)
		return
	}

	// Ensure preceding transfers, compute writes, or BLAS builds are visible to this AS build.
	if fc.dirtyTransfer || fc.dirtyCompute || fc.dirtyAccel {
		srcStage := uint32(0)
		srcAccess := uint32(0)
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
		h.cmdMemoryBarrier(cmd,
			srcStage,
			vkStageAccelerationStructureBuildKHR,
			srcAccess,
			vkAccessAccelerationStructureReadKHR|vkAccessAccelerationStructureWriteKHR|vkAccessShaderReadBit,
		)
		fc.dirtyTransfer = false
		fc.dirtyCompute = false
		fc.dirtyAccel = false
	}

	switch op.Kind {
	case driver.GPUAccelBuildBLAS, driver.GPUAccelRefitBLAS:
		if a.isTLAS {
			h.fail(driver.GPUErrorInvalidDescriptor, "accelOp %d: expected BLAS, got TLAS", op.ID)
			return
		}
		h.buildBLAS(fc, cmd, a, op)
	case driver.GPUAccelBuildTLAS, driver.GPUAccelRefitTLAS:
		if !a.isTLAS {
			h.fail(driver.GPUErrorInvalidDescriptor, "accelOp %d: expected TLAS, got BLAS", op.ID)
			return
		}
		h.buildTLAS(fc, cmd, a, op)
	}
}

func (h *Headless) buildBLAS(fc *frameCtx, cmd uintptr, a *vkAccel, op *driver.GPUAccelOp) {
	geoms := make([]vkAccelGeometryKHR, len(op.Geometries))
	primCounts := make([]uint32, len(op.Geometries))
	ranges := make([]vkAccelBuildRangeInfoKHR, len(op.Geometries))

	for i, g := range op.Geometries {
		vb := h.buffers[g.VertexBuffer]
		if vb == nil || vb.deviceAddr == 0 {
			h.fail(driver.GPUErrorInvalidDescriptor, "BLAS geometry %d references invalid vertex buffer %d", i, g.VertexBuffer)
			return
		}
		vFmt := uint32(vkFormatR32G32B32Sfloat)
		if g.VertexFormat == driver.GPUVertexFloat32x2 {
			if !h.accelFloat2Format {
				h.fail(driver.GPUErrorUnsupported, "BLAS geometry %d uses Float32x2 positions, unsupported by this Vulkan driver", i)
				return
			}
			vFmt = vkFormatR32G32Sfloat
		}
		maxVertex := uint32(0)
		if g.VertexCount > 0 {
			maxVertex = g.VertexCount - 1
		}
		triData := vkAccelGeometryTrianglesDataKHR{
			sType:        vkStructAccelGeometryTrianglesDataKHR,
			vertexFormat: vFmt,
			vertexData:   vb.deviceAddr + g.VertexOffset,
			vertexStride: g.VertexStride,
			maxVertex:    maxVertex,
			indexType:    vkIndexTypeNoneKHR,
		}
		triCount := g.VertexCount / 3
		if g.IndexBuffer != 0 {
			ib := h.buffers[g.IndexBuffer]
			if ib == nil || ib.deviceAddr == 0 {
				h.fail(driver.GPUErrorInvalidDescriptor, "BLAS geometry %d references invalid index buffer %d", i, g.IndexBuffer)
				return
			}
			if g.IndexFormat == driver.GPUIndexUint16 {
				triData.indexType = vkIndexTypeUint16
			} else {
				triData.indexType = vkIndexTypeUint32
			}
			triData.indexData = ib.deviceAddr + g.IndexOffset
			triCount = g.IndexCount / 3
		}
		geoms[i] = vkAccelGeometryKHR{
			sType:        vkStructAccelGeometryKHR,
			geometryType: vkGeometryTypeTrianglesKHR,
			flags:        vkAccelGeomFlags(g.Flags),
		}
		*(*vkAccelGeometryTrianglesDataKHR)(unsafe.Pointer(&geoms[i].geometry[0])) = triData
		primCounts[i] = triCount
		ranges[i] = vkAccelBuildRangeInfoKHR{
			primitiveCount: triCount,
		}
	}

	refit := op.Kind == driver.GPUAccelRefitBLAS && a.built && a.flags&driver.GPUAccelBuildAllowUpdate != 0
	mode := uint32(vkAccelBuildModeBuildKHR)
	if refit {
		mode = vkAccelBuildModeUpdateKHR
	}
	bgi := vkAccelBuildGeometryInfoKHR{
		sType:         vkStructAccelBuildGeometryInfoKHR,
		typ:           vkAccelTypeBottomLevelKHR,
		flags:         vkAccelBuildFlags(a.flags),
		mode:          mode,
		geometryCount: uint32(len(geoms)),
		pGeometries:   uintptr(unsafe.Pointer(&geoms[0])),
	}
	sizes := vkAccelBuildSizesInfoKHR{sType: vkStructAccelBuildSizesInfoKHR}
	vkCall(h.fn.getAccelBuildSizes, h.device, vkAccelBuildTypeDeviceKHR,
		uintptr(unsafe.Pointer(&bgi)), uintptr(unsafe.Pointer(&primCounts[0])), uintptr(unsafe.Pointer(&sizes)))
	runtime.KeepAlive(primCounts)

	recreated, err := h.ensureAccelStorage(a, sizes.accelerationStructureSize)
	if err != nil {
		h.fail(driver.GPUErrorOutOfMemory, "BuildBLAS %d: %v", op.ID, err)
		return
	}
	if recreated {
		refit = false
		bgi.mode = vkAccelBuildModeBuildKHR
	}
	scratchNeed := sizes.buildScratchSize
	if refit {
		scratchNeed = sizes.updateScratchSize
		bgi.srcAccelerationStructure = a.handle
	}
	bgi.dstAccelerationStructure = a.handle
	scratchAddr, err := h.allocAccelScratch(fc, scratchNeed)
	if err != nil {
		h.fail(driver.GPUErrorOutOfMemory, "BuildBLAS %d scratch: %v", op.ID, err)
		return
	}
	bgi.scratchData = scratchAddr

	pRange := &ranges[0]
	vkCall(h.fn.cmdBuildAccelKHR, cmd, 1, uintptr(unsafe.Pointer(&bgi)), uintptr(unsafe.Pointer(&pRange)))
	runtime.KeepAlive(geoms)
	runtime.KeepAlive(ranges)
	runtime.KeepAlive(&pRange)
	runtime.KeepAlive(&bgi)

	a.built = true
	fc.dirtyAccel = true
}

func (h *Headless) buildTLAS(fc *frameCtx, cmd uintptr, a *vkAccel, op *driver.GPUAccelOp) {
	const vkInstanceSize = 64
	instCount := uint32(len(op.Instances))
	bufBytes := uint64(max(instCount, 1)) * vkInstanceSize

	st, off, err := h.allocStaging(fc.slot, bufBytes, false, true)
	if err != nil {
		h.fail(driver.GPUErrorOutOfMemory, "BuildTLAS %d instance staging: %v", op.ID, err)
		return
	}
	dst := unsafe.Slice((*byte)(unsafe.Add(st.ptr, off)), int(bufBytes))
	clear(dst)

	instBLASAddrs := make([]uint64, len(op.Instances))
	for i, inst := range op.Instances {
		ba := h.accels[inst.BLAS]
		if ba == nil || ba.isTLAS || ba.handle == 0 || ba.deviceAddr == 0 {
			h.fail(driver.GPUErrorInvalidDescriptor, "BuildTLAS %d: instance %d references unbuilt BLAS %d", op.ID, i, inst.BLAS)
			return
		}
		instBLASAddrs[i] = ba.deviceAddr
		d := dst[i*vkInstanceSize:]
		// VkTransformMatrixKHR is 3x4 row-major float32[3][4].
		for row := range 3 {
			for col := range 4 {
				binary.LittleEndian.PutUint32(d[(row*4+col)*4:], math.Float32bits(inst.Transform[row][col]))
			}
		}
		// offset 48: instanceCustomIndex (bits 0..23) | mask (bits 24..31).
		word0 := (inst.CustomIndex & 0x00FFFFFF) | (uint32(inst.Mask) << 24)
		binary.LittleEndian.PutUint32(d[48:], word0)
		// offset 52: sbtRecordOffset (0, bits 0..23) | flags (bits 24..31).
		word1 := (uint32(inst.Flags) & 0xFF) << 24
		binary.LittleEndian.PutUint32(d[52:], word1)
		// offset 56: BLAS device address.
		binary.LittleEndian.PutUint64(d[56:], ba.deviceAddr)
	}

	instData := vkAccelGeometryInstancesDataKHR{
		sType:           vkStructAccelGeometryInstancesDataKHR,
		arrayOfPointers: 0,
		data:            st.deviceAddr + off,
	}
	geom := vkAccelGeometryKHR{
		sType:        vkStructAccelGeometryKHR,
		geometryType: vkGeometryTypeInstancesKHR,
	}
	*(*vkAccelGeometryInstancesDataKHR)(unsafe.Pointer(&geom.geometry[0])) = instData

	// Refit (UPDATE) is valid only when previously built with AllowUpdate and each
	// instance still references the same BLAS (matching Metal / software semantics).
	refit := op.Kind == driver.GPUAccelRefitTLAS &&
		a.built &&
		a.flags&driver.GPUAccelBuildAllowUpdate != 0 &&
		slices.Equal(instBLASAddrs, a.lastInstBLAS)

	mode := uint32(vkAccelBuildModeBuildKHR)
	if refit {
		mode = vkAccelBuildModeUpdateKHR
	}
	bgi := vkAccelBuildGeometryInfoKHR{
		sType:         vkStructAccelBuildGeometryInfoKHR,
		typ:           vkAccelTypeTopLevelKHR,
		flags:         vkAccelBuildFlags(a.flags),
		mode:          mode,
		geometryCount: 1,
		pGeometries:   uintptr(unsafe.Pointer(&geom)),
	}
	sizes := vkAccelBuildSizesInfoKHR{sType: vkStructAccelBuildSizesInfoKHR}
	vkCall(h.fn.getAccelBuildSizes, h.device, vkAccelBuildTypeDeviceKHR,
		uintptr(unsafe.Pointer(&bgi)), uintptr(unsafe.Pointer(&instCount)), uintptr(unsafe.Pointer(&sizes)))

	recreated, err := h.ensureAccelStorage(a, sizes.accelerationStructureSize)
	if err != nil {
		h.fail(driver.GPUErrorOutOfMemory, "BuildTLAS %d: %v", op.ID, err)
		return
	}
	if recreated {
		refit = false
		bgi.mode = vkAccelBuildModeBuildKHR
	}
	scratchNeed := sizes.buildScratchSize
	if refit {
		scratchNeed = sizes.updateScratchSize
		bgi.srcAccelerationStructure = a.handle
	}
	bgi.dstAccelerationStructure = a.handle
	scratchAddr, err := h.allocAccelScratch(fc, scratchNeed)
	if err != nil {
		h.fail(driver.GPUErrorOutOfMemory, "BuildTLAS %d scratch: %v", op.ID, err)
		return
	}
	bgi.scratchData = scratchAddr

	rng := vkAccelBuildRangeInfoKHR{primitiveCount: instCount}
	pRange := &rng
	vkCall(h.fn.cmdBuildAccelKHR, cmd, 1, uintptr(unsafe.Pointer(&bgi)), uintptr(unsafe.Pointer(&pRange)))
	runtime.KeepAlive(&geom)
	runtime.KeepAlive(&rng)
	runtime.KeepAlive(&pRange)
	runtime.KeepAlive(&bgi)

	a.built = true
	a.lastInstBLAS = instBLASAddrs
	fc.dirtyAccel = true
}
