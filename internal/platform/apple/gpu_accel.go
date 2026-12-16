//go:build darwin

package apple

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/internal/driver"
)

// Acceleration structures are MTLAccelerationStructure objects: a BLAS a primitive one of triangle geometry, a TLAS an instance one whose instances name their BLAS by index and carry the app's custom index as Metal's user ID. Builds and refits run on an MTLAccelerationStructureCommandEncoder of the frame's command buffer, in recorded order with copies and passes, and Metal's hazard tracking orders them with the passes that read them. Compute and render passes bind a TLAS at a buffer index and make the BLAS it names resident with useResource:usage: (compute) or useResource:usage:stages: (render), as the shader reaches them only through the TLAS.

const (
	mtlAccelUsageRefit           = 1
	mtlAccelUsagePreferFastBuild = 2
	mtlInstanceDescriptorUserID  = 1
	mtlResourceStorageModePriv   = 2 << 4
	mtlResourceUsageRead         = 1
	mtlRenderStageVertex         = 1 << 0
	mtlRenderStageFragment       = 1 << 1
	mtlAttributeFormatFloat2     = 29
	mtlAttributeFormatFloat3     = 30
	mtlIndexTypeUInt16           = 0
	mtlIndexTypeUInt32           = 1
	// mtlInstanceDescriptorSize is MTLAccelerationStructureUserIDInstanceDescriptor's size: a packed 4x3 transform and five uint32s.
	mtlInstanceDescriptorSize = 68
)

var (
	selSetComputeAccelerationStructure  = sel("setAccelerationStructure:atBufferIndex:")
	selSetVertexAccelerationStructure   = sel("setVertexAccelerationStructure:atBufferIndex:")
	selSetFragmentAccelerationStructure = sel("setFragmentAccelerationStructure:atBufferIndex:")
	selUseResourceUsage                 = sel("useResource:usage:")
	selUseResourceUsageStages           = sel("useResource:usage:stages:")
	selAccelSizes                       = sel("accelerationStructureSizesWithDescriptor:")
	selBuildAccel                       = sel("buildAccelerationStructure:descriptor:scratchBuffer:scratchBufferOffset:")
	selRefitAccel                       = sel("refitAccelerationStructure:descriptor:destination:scratchBuffer:scratchBufferOffset:")
)

// mtlAccelSizes is MTLAccelerationStructureSizes.
type mtlAccelSizes struct {
	accel, buildScratch, refitScratch uint
}

// gpuAccel is a BLAS or a TLAS: its Metal object, the scratch buffer its builds and refits use, and, for a TLAS, the BLAS objects its instances name, which it keeps alive.
type gpuAccel struct {
	blas    *driver.GPUBLASDesc
	tlas    *driver.GPUTLASDesc
	object  objc.ID // MTLAccelerationStructure, 0 until built
	scratch objc.ID
	// instanced are the unique BLAS a TLAS's instances name (retained), and instObjects each instance's BLAS object in instance order (unretained; lifetime held by instanced).
	instanced   []objc.ID
	instObjects []objc.ID
}

func (a *gpuAccel) release() {
	for _, o := range append([]objc.ID{a.object, a.scratch}, a.instanced...) {
		if o != 0 {
			o.Send(selRelease)
		}
	}
	a.object, a.scratch, a.instanced, a.instObjects = 0, 0, nil, nil
}

// metalSupportsRayQuery reports whether dev runs ray queries in compute and render stages: Apple GPUs from Apple7 (A14, M1) on with Metal 2.4+ (macOS 12 / iOS 15 / tvOS 16, which adds user-ID instance descriptors, render-stage ray tracing and intersection_query).
func metalSupportsRayQuery(dev objc.ID) bool {
	if dev == 0 || !objc.Send[bool](dev, sel("respondsToSelector:"), sel("supportsRaytracing")) || !objc.Send[bool](dev, sel("supportsRaytracing")) {
		return false
	}
	if !objc.Send[bool](dev, sel("respondsToSelector:"), sel("supportsRaytracingFromRender")) || !objc.Send[bool](dev, sel("supportsRaytracingFromRender")) {
		return false
	}
	cls := objc.ID(Class("MTLInstanceAccelerationStructureDescriptor"))
	return cls != 0 && objc.Send[bool](cls, sel("instancesRespondToSelector:"), sel("setInstanceDescriptorType:"))
}

// metalSupportsHardwareRayQuery reports whether dev traces ray queries on dedicated ray-tracing hardware: Apple GPUs from Apple9 (A17 Pro, M3) on, gated on metalSupportsRayQuery.
func metalSupportsHardwareRayQuery(dev objc.ID) bool {
	if !metalSupportsRayQuery(dev) {
		return false
	}
	return objc.Send[bool](dev, sel("respondsToSelector:"), sel("supportsFamily:")) &&
		objc.Send[bool](dev, sel("supportsFamily:"), int(mtlGPUFamilyApple9))
}

func (r *gpuRender) accelResourceOp(op *driver.GPUResourceOp) {
	if r.accels == nil {
		r.accels = map[driver.GPUID]*gpuAccel{}
	}
	switch op.Kind {
	case driver.GPUOpCreateBLAS, driver.GPUOpCreateTLAS:
		if old := r.accels[op.ID]; old != nil {
			old.release()
		}
		r.accels[op.ID] = &gpuAccel{blas: op.BLAS, tlas: op.TLAS}
	case driver.GPUOpDestroyBLAS, driver.GPUOpDestroyTLAS:
		if a := r.accels[op.ID]; a != nil {
			a.release()
			delete(r.accels, op.ID)
		}
	}
}

func (f *frameRun) accelEncoder() objc.ID {
	if f.accel == 0 {
		f.endBlit()
		f.accel = f.commandBuffer().Send(sel("accelerationStructureCommandEncoder"))
	}
	return f.accel
}

func (f *frameRun) endAccel() {
	if f.accel != 0 {
		f.accel.Send(selEndEncoding)
		f.accel = 0
	}
}

// accelOp encodes one build or refit.
func (r *gpuRender) accelOp(f *frameRun, op *driver.GPUAccelOp) {
	a := r.accels[op.ID]
	if a == nil {
		r.fail(driver.GPUErrorInvalidDescriptor, "an acceleration structure build names %d, which does not exist", op.ID)
		return
	}
	var desc objc.ID
	var err error
	refit := op.Kind == driver.GPUAccelRefitBLAS || op.Kind == driver.GPUAccelRefitTLAS
	switch op.Kind {
	case driver.GPUAccelBuildBLAS, driver.GPUAccelRefitBLAS:
		if a.blas == nil {
			err = fmt.Errorf("%d is not a BLAS", op.ID)
			break
		}
		desc, err = r.primitiveAccelDesc(a.blas.Flags, op.Geometries)
	case driver.GPUAccelBuildTLAS, driver.GPUAccelRefitTLAS:
		if a.tlas == nil {
			err = fmt.Errorf("%d is not a TLAS", op.ID)
			break
		}
		var instanced, instObjects []objc.ID
		desc, instanced, instObjects, err = r.instanceAccelDesc(f, a.tlas.Flags, op.Instances)
		if err == nil {
			// Metal refits an instance structure only when instance count and each instance's BLAS object are unchanged; anything else is built again.
			if refit && (a.object == 0 || !slices.Equal(instObjects, a.instObjects)) {
				refit = false
			}
			for _, o := range a.instanced {
				o.Send(selRelease)
			}
			a.instanced, a.instObjects = instanced, instObjects
		}
	}
	if err != nil {
		r.fail(driver.GPUErrorInvalidDescriptor, "%v", err)
		return
	}
	defer desc.Send(selRelease)
	sizes := objc.Send[mtlAccelSizes](r.device, selAccelSizes, desc)
	if refit && (a.object == 0 || uint(a.object.Send(sel("size"))) < sizes.accel) {
		refit = false
	}
	allocated := false
	if !refit && (a.object == 0 || uint(a.object.Send(sel("size"))) < sizes.accel) {
		if a.object != 0 {
			a.object.Send(selRelease)
		}
		a.object = r.device.Send(sel("newAccelerationStructureWithSize:"), sizes.accel)
		if a.object == 0 {
			r.fail(driver.GPUErrorOutOfMemory, "Metal could not allocate a %d-byte acceleration structure", sizes.accel)
			return
		}
		allocated = true
	}
	need := max(sizes.buildScratch, sizes.refitScratch, 4)
	if a.scratch == 0 || uint(a.scratch.Send(sel("length"))) < need {
		if a.scratch != 0 {
			a.scratch.Send(selRelease)
		}
		a.scratch = r.device.Send(sel("newBufferWithLength:options:"), need, uint(mtlResourceStorageModePriv))
		if a.scratch == 0 {
			if allocated && a.object != 0 {
				a.object.Send(selRelease)
				a.object = 0
			}
			r.fail(driver.GPUErrorOutOfMemory, "Metal could not allocate a %d-byte acceleration structure scratch buffer", need)
			return
		}
	}
	enc := f.accelEncoder()
	if refit {
		enc.Send(selRefitAccel, a.object, desc, objc.ID(0), a.scratch, uint(0))
	} else {
		enc.Send(selBuildAccel, a.object, desc, a.scratch, uint(0))
	}
}

func accelUsage(flags driver.GPUAccelBuildFlags) uint {
	var u uint
	if flags&driver.GPUAccelBuildAllowUpdate != 0 {
		u |= mtlAccelUsageRefit
	}
	if flags&driver.GPUAccelBuildPreferFastBuild != 0 {
		u |= mtlAccelUsagePreferFastBuild
	}
	return u
}

// primitiveAccelDesc makes the retained MTLPrimitiveAccelerationStructureDescriptor of a BLAS's geometries.
func (r *gpuRender) primitiveAccelDesc(flags driver.GPUAccelBuildFlags, geoms []driver.GPUBLASTriangleGeometry) (objc.ID, error) {
	list := objc.ID(Class("NSMutableArray")).Send(selNew)
	defer list.Send(selRelease)
	for i, g := range geoms {
		vb := r.buffers[g.VertexBuffer]
		if vb == 0 {
			return 0, fmt.Errorf("BLAS geometry %d names vertex buffer %d, which does not exist", i, g.VertexBuffer)
		}
		gd := objc.ID(Class("MTLAccelerationStructureTriangleGeometryDescriptor")).Send(selNew)
		gd.Send(sel("setVertexBuffer:"), vb)
		gd.Send(sel("setVertexBufferOffset:"), uint(g.VertexOffset))
		gd.Send(sel("setVertexStride:"), uint(g.VertexStride))
		// A float4 position's x, y and z are a float3's; Metal reads float2 positions where it takes a vertex format.
		switch g.VertexFormat {
		case driver.GPUVertexFloat32x2:
			if !objc.Send[bool](gd, sel("respondsToSelector:"), sel("setVertexFormat:")) {
				gd.Send(selRelease)
				return 0, fmt.Errorf("BLAS geometry %d has 2-component positions, which this Metal version cannot read", i)
			}
			gd.Send(sel("setVertexFormat:"), uint(mtlAttributeFormatFloat2))
		default:
			if objc.Send[bool](gd, sel("respondsToSelector:"), sel("setVertexFormat:")) {
				gd.Send(sel("setVertexFormat:"), uint(mtlAttributeFormatFloat3))
			}
		}
		triangles := g.VertexCount / 3
		if g.IndexBuffer != 0 {
			ib := r.buffers[g.IndexBuffer]
			if ib == 0 {
				gd.Send(selRelease)
				return 0, fmt.Errorf("BLAS geometry %d names index buffer %d, which does not exist", i, g.IndexBuffer)
			}
			gd.Send(sel("setIndexBuffer:"), ib)
			gd.Send(sel("setIndexBufferOffset:"), uint(g.IndexOffset))
			it := uint(mtlIndexTypeUInt32)
			if g.IndexFormat == driver.GPUIndexUint16 {
				it = mtlIndexTypeUInt16
			}
			gd.Send(sel("setIndexType:"), it)
			triangles = g.IndexCount / 3
		}
		gd.Send(sel("setTriangleCount:"), uint(triangles))
		gd.Send(sel("setOpaque:"), g.Flags&driver.GPUAccelGeometryOpaque != 0)
		gd.Send(sel("setAllowDuplicateIntersectionFunctionInvocation:"), g.Flags&driver.GPUAccelGeometryNoDuplicateAnyHit == 0)
		list.Send(sel("addObject:"), gd)
		gd.Send(selRelease)
	}
	desc := objc.ID(Class("MTLPrimitiveAccelerationStructureDescriptor")).Send(selNew)
	desc.Send(sel("setGeometryDescriptors:"), list)
	desc.Send(sel("setUsage:"), accelUsage(flags))
	return desc, nil
}

// instanceAccelDesc makes the retained MTLInstanceAccelerationStructureDescriptor of a TLAS's instances, writing their descriptors to the frame's staging memory. It returns the unique retained BLAS objects and each instance's BLAS object in instance order.
func (r *gpuRender) instanceAccelDesc(f *frameRun, flags driver.GPUAccelBuildFlags, insts []driver.GPUTLASInstance) (objc.ID, []objc.ID, []objc.ID, error) {
	var objects []objc.ID
	instObjects := make([]objc.ID, len(insts))
	index := map[driver.GPUID]uint32{}
	data := make([]byte, max(len(insts), 1)*mtlInstanceDescriptorSize)
	for i, inst := range insts {
		a := r.accels[inst.BLAS]
		if a == nil || a.blas == nil || a.object == 0 {
			for _, o := range objects {
				o.Send(selRelease)
			}
			return 0, nil, nil, fmt.Errorf("TLAS instance %d names BLAS %d, which is not built", i, inst.BLAS)
		}
		instObjects[i] = a.object
		k, ok := index[inst.BLAS]
		if !ok {
			k = uint32(len(objects))
			index[inst.BLAS] = k
			objects = append(objects, a.object.Send(selRetain))
		}
		d := data[i*mtlInstanceDescriptorSize:]
		// MTLPackedFloat4x3 holds the transform's four columns.
		for c := range 4 {
			for row := range 3 {
				binary.LittleEndian.PutUint32(d[(c*3+row)*4:], math.Float32bits(inst.Transform[row][c]))
			}
		}
		binary.LittleEndian.PutUint32(d[48:], uint32(inst.Flags))
		binary.LittleEndian.PutUint32(d[52:], uint32(inst.Mask))
		binary.LittleEndian.PutUint32(d[56:], 0) // intersectionFunctionTableOffset
		binary.LittleEndian.PutUint32(d[60:], k)
		binary.LittleEndian.PutUint32(d[64:], inst.CustomIndex)
	}
	buf, off := f.staging(data, 4)
	if buf == 0 {
		for _, o := range objects {
			o.Send(selRelease)
		}
		return 0, nil, nil, fmt.Errorf("Metal could not stage %d TLAS instances", len(insts))
	}
	list := objc.ID(Class("NSMutableArray")).Send(selNew)
	defer list.Send(selRelease)
	for _, o := range objects {
		list.Send(sel("addObject:"), o)
	}
	desc := objc.ID(Class("MTLInstanceAccelerationStructureDescriptor")).Send(selNew)
	desc.Send(sel("setInstancedAccelerationStructures:"), list)
	desc.Send(sel("setInstanceCount:"), uint(len(insts)))
	desc.Send(sel("setInstanceDescriptorBuffer:"), buf)
	desc.Send(sel("setInstanceDescriptorBufferOffset:"), off)
	desc.Send(sel("setInstanceDescriptorStride:"), uint(mtlInstanceDescriptorSize))
	desc.Send(sel("setInstanceDescriptorType:"), uint(mtlInstanceDescriptorUserID))
	desc.Send(sel("setUsage:"), accelUsage(flags))
	return desc, objects, instObjects, nil
}

// bindComputeAccel binds the TLAS of ge at slot and makes the BLAS it names resident for the pass.
func (r *gpuRender) bindComputeAccel(enc objc.ID, slot uint32, ge *gpuBindGroupEntry) {
	a := r.accels[ge.entry.AccelerationStructure]
	if a == nil || a.object == 0 {
		return
	}
	Msg(enc, selSetComputeAccelerationStructure, uintptr(a.object), uintptr(slot))
	for _, o := range a.instanced {
		Msg(enc, selUseResourceUsage, uintptr(o), uintptr(mtlResourceUsageRead))
	}
}
