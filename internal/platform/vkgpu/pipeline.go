package vkgpu

import (
	"fmt"
	"runtime"
	"slices"
	"unsafe"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/shaderir"
	"github.com/nsgo-dev/nsgo/internal/shaderir/spirv"
)

type vkBindGroupLayout struct {
	handle  uint64
	entries []driver.GPUBindGroupLayoutEntry
	bySlot  map[uint32]driver.GPUBindGroupLayoutEntry
	dynCnt  int
}

type vkBindGroup struct {
	layout   *vkBindGroupLayout
	pool     uint64
	set      uint64
	entries  []driver.GPUBindGroupEntry
	tlasGens map[uint32]uint64 // binding -> last written TLAS generation
	written  bool
}

type vkComputePipeline struct {
	layout    uint64
	pipeline  uint64
	ownedDSLs []uint64 // synthesized descriptor set layouts if pipeline had empty Layouts
	setCount  uint32
	workgroup [3]uint32
}

func vkDescriptorTypeForEntry(e driver.GPUBindGroupLayoutEntry) (uint32, bool) {
	switch e.Type {
	case driver.GPUBindingUniform:
		if e.HasDynamicOffset {
			return vkDescTypeUniformBufferDynamic, true
		}
		return vkDescTypeUniformBuffer, true
	case driver.GPUBindingStorageRead, driver.GPUBindingStorage:
		if e.HasDynamicOffset {
			return vkDescTypeStorageBufferDynamic, true
		}
		return vkDescTypeStorageBuffer, true
	case driver.GPUBindingStorageTexture:
		return vkDescTypeStorageImage, true
	case driver.GPUBindingTexture:
		return vkDescTypeSampledImage, true
	case driver.GPUBindingSampler, driver.GPUBindingComparisonSampler:
		return vkDescTypeSampler, true
	case driver.GPUBindingAccelerationStructure:
		return vkDescTypeAccelerationStructureKHR, true
	default:
		return 0, false
	}
}

func vkDescriptorTypeForShaderKind(k shaderir.BindingKind) uint32 {
	switch k {
	case shaderir.BindingUniformBuffer:
		return vkDescTypeUniformBuffer
	case shaderir.BindingStorageBufferRead, shaderir.BindingStorageBufferReadWrite:
		return vkDescTypeStorageBuffer
	case shaderir.BindingStorageTexture:
		return vkDescTypeStorageImage
	case shaderir.BindingTexture:
		return vkDescTypeSampledImage
	case shaderir.BindingSampler:
		return vkDescTypeSampler
	case shaderir.BindingAccelerationStructure:
		return vkDescTypeAccelerationStructureKHR
	default:
		return vkDescTypeStorageBuffer
	}
}

func (h *Headless) createBindGroupLayout(id driver.GPUID, desc *driver.GPUBindGroupLayoutDesc) {
	if desc == nil {
		h.fail(driver.GPUErrorInvalidDescriptor, "CreateBindGroupLayout %d: nil descriptor", id)
		return
	}
	if old := h.layouts[id]; old != nil {
		handle := old.handle
		h.deferDestroy(func() {
			if handle != 0 {
				vkCall(h.fn.destroyDescSetLay, h.device, uintptr(handle), 0)
			}
		})
		delete(h.layouts, id)
	}

	entries := slices.Clone(desc.Entries)
	slices.SortFunc(entries, func(a, b driver.GPUBindGroupLayoutEntry) int {
		if a.Binding < b.Binding {
			return -1
		}
		if a.Binding > b.Binding {
			return 1
		}
		return 0
	})

	bindings := make([]vkDescriptorSetLayoutBinding, len(entries))
	bySlot := make(map[uint32]driver.GPUBindGroupLayoutEntry, len(entries))
	dynCnt := 0
	for i, e := range entries {
		dt, ok := vkDescriptorTypeForEntry(e)
		if !ok {
			h.fail(driver.GPUErrorInvalidDescriptor, "CreateBindGroupLayout %d: unsupported binding type %d", id, e.Type)
			return
		}
		if dt == vkDescTypeAccelerationStructureKHR && !h.hasRayQuery {
			h.fail(driver.GPUErrorUnsupported, "CreateBindGroupLayout %d: acceleration structures are not supported on this device", id)
			return
		}
		if e.HasDynamicOffset {
			dynCnt++
		}
		bindings[i] = vkDescriptorSetLayoutBinding{
			binding:         e.Binding,
			descriptorType:  dt,
			descriptorCount: 1,
			stageFlags:      vkShaderStageComputeBit,
		}
		bySlot[e.Binding] = e
	}

	ci := vkDescriptorSetLayoutCreateInfo{
		sType:        vkStructDescriptorSetLayoutCreateInfo,
		bindingCount: uint32(len(bindings)),
	}
	if len(bindings) > 0 {
		ci.pBindings = uintptr(unsafe.Pointer(&bindings[0]))
	}
	var handle uint64
	r := int32(vkCall(h.fn.createDescSetLay, h.device, uintptr(unsafe.Pointer(&ci)), 0, uintptr(unsafe.Pointer(&handle))))
	runtime.KeepAlive(bindings)
	runtime.KeepAlive(&ci)
	if r != vkSuccess || handle == 0 {
		h.fail(driver.GPUErrorFailed, "vkCreateDescriptorSetLayout(%d) failed (VkResult %d)", id, r)
		return
	}
	h.layouts[id] = &vkBindGroupLayout{
		handle:  handle,
		entries: entries,
		bySlot:  bySlot,
		dynCnt:  dynCnt,
	}
}

func (h *Headless) createDescriptorPool() (uint64, error) {
	sizes := []vkDescriptorPoolSize{
		{descriptorType: vkDescTypeUniformBuffer, descriptorCount: 512},
		{descriptorType: vkDescTypeUniformBufferDynamic, descriptorCount: 512},
		{descriptorType: vkDescTypeStorageBuffer, descriptorCount: 4096},
		{descriptorType: vkDescTypeStorageBufferDynamic, descriptorCount: 256},
		{descriptorType: vkDescTypeSampledImage, descriptorCount: 512},
		{descriptorType: vkDescTypeStorageImage, descriptorCount: 512},
		{descriptorType: vkDescTypeSampler, descriptorCount: 512},
	}
	if h.hasRayQuery {
		sizes = append(sizes, vkDescriptorPoolSize{
			descriptorType:  vkDescTypeAccelerationStructureKHR,
			descriptorCount: 256,
		})
	}
	ci := vkDescriptorPoolCreateInfo{
		sType:         vkStructDescriptorPoolCreateInfo,
		flags:         vkDescPoolCreateFreeDescriptorSetBit,
		maxSets:       256,
		poolSizeCount: uint32(len(sizes)),
		pPoolSizes:    uintptr(unsafe.Pointer(&sizes[0])),
	}
	var pool uint64
	r := int32(vkCall(h.fn.createDescPool, h.device, uintptr(unsafe.Pointer(&ci)), 0, uintptr(unsafe.Pointer(&pool))))
	runtime.KeepAlive(sizes)
	runtime.KeepAlive(&ci)
	if r != vkSuccess || pool == 0 {
		return 0, fmt.Errorf("vkCreateDescriptorPool failed (VkResult %d)", r)
	}
	h.descPools = append(h.descPools, pool)
	return pool, nil
}

func (h *Headless) allocDescriptorSet(dsl uint64) (pool, set uint64, err error) {
	tryPool := func(p uint64) (uint64, int32) {
		ai := vkDescriptorSetAllocateInfo{
			sType:              vkStructDescriptorSetAllocateInfo,
			descriptorPool:     p,
			descriptorSetCount: 1,
			pSetLayouts:        uintptr(unsafe.Pointer(&dsl)),
		}
		var s uint64
		r := int32(vkCall(h.fn.allocDescSets, h.device, uintptr(unsafe.Pointer(&ai)), uintptr(unsafe.Pointer(&s))))
		runtime.KeepAlive(&dsl)
		runtime.KeepAlive(&ai)
		return s, r
	}
	for _, p := range slices.Backward(h.descPools) {
		s, r := tryPool(p)
		if r == vkSuccess && s != 0 {
			return p, s, nil
		}
		if r != vkErrorOutOfPoolMemory && r != vkErrorFragmentedPool {
			return 0, 0, fmt.Errorf("vkAllocateDescriptorSets failed (VkResult %d)", r)
		}
	}
	p, err := h.createDescriptorPool()
	if err != nil {
		return 0, 0, err
	}
	s, r := tryPool(p)
	if r != vkSuccess || s == 0 {
		return 0, 0, fmt.Errorf("vkAllocateDescriptorSets (new pool) failed (VkResult %d)", r)
	}
	return p, s, nil
}

func (h *Headless) destroyBindGroupImmediate(g *vkBindGroup) {
	if g == nil || g.set == 0 || g.pool == 0 || h.fn.freeDescSets == 0 {
		return
	}
	set := g.set
	vkCall(h.fn.freeDescSets, h.device, uintptr(g.pool), 1, uintptr(unsafe.Pointer(&set)))
	runtime.KeepAlive(&set)
	g.set = 0
}

func (h *Headless) createBindGroup(id driver.GPUID, desc *driver.GPUBindGroupDesc) {
	if desc == nil {
		h.fail(driver.GPUErrorInvalidDescriptor, "CreateBindGroup %d: nil descriptor", id)
		return
	}
	if old := h.groups[id]; old != nil {
		h.deferDestroy(func() { h.destroyBindGroupImmediate(old) })
		delete(h.groups, id)
	}
	layout := h.layouts[desc.Layout]
	if layout == nil {
		h.fail(driver.GPUErrorInvalidDescriptor, "CreateBindGroup %d: bind group layout %d does not exist", id, desc.Layout)
		return
	}
	pool, set, err := h.allocDescriptorSet(layout.handle)
	if err != nil {
		h.fail(driver.GPUErrorOutOfMemory, "CreateBindGroup %d: %v", id, err)
		return
	}
	bg := &vkBindGroup{
		layout:   layout,
		pool:     pool,
		set:      set,
		entries:  slices.Clone(desc.Entries),
		tlasGens: map[uint32]uint64{},
	}
	h.groups[id] = bg
	// Populate descriptors immediately if all referenced TLASes are already built;
	// otherwise defer until first bind after BuildTLAS.
	if h.allTLASBuilt(bg) {
		if err := h.writeBindGroupDescriptors(bg); err != nil {
			h.fail(driver.GPUErrorInvalidDescriptor, "CreateBindGroup %d: %v", id, err)
		}
	}
}

func (h *Headless) allTLASBuilt(bg *vkBindGroup) bool {
	for _, e := range bg.entries {
		le, ok := bg.layout.bySlot[e.Binding]
		if !ok || le.Type != driver.GPUBindingAccelerationStructure {
			continue
		}
		a := h.accels[e.AccelerationStructure]
		if a == nil || !a.isTLAS || a.handle == 0 {
			return false
		}
	}
	return true
}

func (h *Headless) ensureBindGroupCurrent(bg *vkBindGroup) error {
	if bg == nil {
		return fmt.Errorf("nil bind group")
	}
	if !bg.written {
		return h.writeBindGroupDescriptors(bg)
	}
	// Check if any bound TLAS handle was recreated (generation bumped).
	needsRefresh := false
	for _, e := range bg.entries {
		le, ok := bg.layout.bySlot[e.Binding]
		if !ok || le.Type != driver.GPUBindingAccelerationStructure {
			continue
		}
		a := h.accels[e.AccelerationStructure]
		if a == nil || !a.isTLAS || a.handle == 0 {
			return fmt.Errorf("TLAS %d is not built", e.AccelerationStructure)
		}
		if bg.tlasGens[e.Binding] != a.gen {
			needsRefresh = true
			break
		}
	}
	if !needsRefresh {
		return nil
	}
	// Allocate a fresh VkDescriptorSet so any in-flight command buffer referencing the old set stays valid.
	oldPool, oldSet := bg.pool, bg.set
	pool, set, err := h.allocDescriptorSet(bg.layout.handle)
	if err != nil {
		return err
	}
	bg.pool = pool
	bg.set = set
	bg.written = false
	h.deferDestroy(func() {
		if oldSet != 0 && oldPool != 0 {
			s := oldSet
			vkCall(h.fn.freeDescSets, h.device, uintptr(oldPool), 1, uintptr(unsafe.Pointer(&s)))
			runtime.KeepAlive(&s)
		}
	})
	return h.writeBindGroupDescriptors(bg)
}

func (h *Headless) writeBindGroupDescriptors(bg *vkBindGroup) error {
	writes := make([]vkWriteDescriptorSet, 0, len(bg.entries))
	bufInfos := make([]vkDescriptorBufferInfo, 0, len(bg.entries))
	imgInfos := make([]vkDescriptorImageInfo, 0, len(bg.entries))
	accelInfos := make([]vkWriteDescriptorSetAccelKHR, 0, 2)
	accelHandles := make([]uint64, 0, 2)

	// Pre-allocate exact capacity so backing arrays never relocate while taking element pointers.
	var nBuf, nImg, nAccel int
	for _, e := range bg.entries {
		le, ok := bg.layout.bySlot[e.Binding]
		if !ok {
			continue
		}
		switch le.Type {
		case driver.GPUBindingUniform, driver.GPUBindingStorageRead, driver.GPUBindingStorage:
			nBuf++
		case driver.GPUBindingTexture, driver.GPUBindingStorageTexture, driver.GPUBindingSampler, driver.GPUBindingComparisonSampler:
			nImg++
		case driver.GPUBindingAccelerationStructure:
			nAccel++
		}
	}
	bufInfos = make([]vkDescriptorBufferInfo, 0, nBuf)
	imgInfos = make([]vkDescriptorImageInfo, 0, nImg)
	accelInfos = make([]vkWriteDescriptorSetAccelKHR, 0, nAccel)
	accelHandles = make([]uint64, 0, nAccel)

	for _, e := range bg.entries {
		le, ok := bg.layout.bySlot[e.Binding]
		if !ok {
			continue
		}
		dt, ok := vkDescriptorTypeForEntry(le)
		if !ok {
			continue
		}
		w := vkWriteDescriptorSet{
			sType:           vkStructWriteDescriptorSet,
			dstSet:          bg.set,
			dstBinding:      e.Binding,
			descriptorCount: 1,
			descriptorType:  dt,
		}
		switch le.Type {
		case driver.GPUBindingUniform, driver.GPUBindingStorageRead, driver.GPUBindingStorage:
			buf := h.buffers[e.Buffer]
			if buf == nil {
				return fmt.Errorf("binding %d references missing buffer %d", e.Binding, e.Buffer)
			}
			rang := e.Size
			if rang == 0 {
				if e.Offset < buf.logicalSize {
					rang = buf.logicalSize - e.Offset
				} else {
					rang = vkWholeSize
				}
			}
			idx := len(bufInfos)
			bufInfos = append(bufInfos, vkDescriptorBufferInfo{
				buffer: buf.handle,
				offset: e.Offset,
				rang:   rang,
			})
			w.pBufferInfo = uintptr(unsafe.Pointer(&bufInfos[idx]))

		case driver.GPUBindingTexture:
			tex := h.textures[e.Texture]
			if tex == nil {
				return fmt.Errorf("binding %d references missing texture %d", e.Binding, e.Texture)
			}
			idx := len(imgInfos)
			imgInfos = append(imgInfos, vkDescriptorImageInfo{
				imageView:   tex.view,
				imageLayout: vkImageLayoutGeneral,
			})
			w.pImageInfo = uintptr(unsafe.Pointer(&imgInfos[idx]))

		case driver.GPUBindingStorageTexture:
			tex := h.textures[e.Texture]
			if tex == nil {
				return fmt.Errorf("binding %d references missing storage texture %d", e.Binding, e.Texture)
			}
			idx := len(imgInfos)
			imgInfos = append(imgInfos, vkDescriptorImageInfo{
				imageView:   tex.view,
				imageLayout: vkImageLayoutGeneral,
			})
			w.pImageInfo = uintptr(unsafe.Pointer(&imgInfos[idx]))

		case driver.GPUBindingSampler, driver.GPUBindingComparisonSampler:
			samp := h.samplers[e.Sampler]
			if samp == 0 {
				return fmt.Errorf("binding %d references missing sampler %d", e.Binding, e.Sampler)
			}
			idx := len(imgInfos)
			imgInfos = append(imgInfos, vkDescriptorImageInfo{
				sampler: samp,
			})
			w.pImageInfo = uintptr(unsafe.Pointer(&imgInfos[idx]))

		case driver.GPUBindingAccelerationStructure:
			a := h.accels[e.AccelerationStructure]
			if a == nil || !a.isTLAS || a.handle == 0 {
				return fmt.Errorf("binding %d references unbuilt TLAS %d", e.Binding, e.AccelerationStructure)
			}
			hIdx := len(accelHandles)
			accelHandles = append(accelHandles, a.handle)
			aIdx := len(accelInfos)
			accelInfos = append(accelInfos, vkWriteDescriptorSetAccelKHR{
				sType:                      vkStructWriteDescriptorSetAccelKHR,
				accelerationStructureCount: 1,
				pAccelerationStructures:    uintptr(unsafe.Pointer(&accelHandles[hIdx])),
			})
			w.pNext = uintptr(unsafe.Pointer(&accelInfos[aIdx]))
			bg.tlasGens[e.Binding] = a.gen
		}
		writes = append(writes, w)
	}

	if len(writes) > 0 {
		vkCall(h.fn.updateDescSets, h.device, uintptr(len(writes)), uintptr(unsafe.Pointer(&writes[0])), 0, 0)
	}
	runtime.KeepAlive(writes)
	runtime.KeepAlive(bufInfos)
	runtime.KeepAlive(imgInfos)
	runtime.KeepAlive(accelInfos)
	runtime.KeepAlive(accelHandles)
	bg.written = true
	return nil
}

func (h *Headless) destroyComputePipelineImmediate(p *vkComputePipeline) {
	if p == nil {
		return
	}
	if p.pipeline != 0 && h.fn.destroyPipeline != 0 {
		vkCall(h.fn.destroyPipeline, h.device, uintptr(p.pipeline), 0)
		p.pipeline = 0
	}
	if p.layout != 0 && h.fn.destroyPipeLayout != 0 {
		vkCall(h.fn.destroyPipeLayout, h.device, uintptr(p.layout), 0)
		p.layout = 0
	}
	for _, dsl := range p.ownedDSLs {
		if dsl != 0 && h.fn.destroyDescSetLay != 0 {
			vkCall(h.fn.destroyDescSetLay, h.device, uintptr(dsl), 0)
		}
	}
	p.ownedDSLs = nil
}

func (h *Headless) createComputePipeline(id driver.GPUID, desc *driver.GPUComputePipelineDesc) {
	if desc == nil || desc.Compute.IR == nil {
		h.fail(driver.GPUErrorInvalidDescriptor, "CreateComputePipeline %d: missing compute shader IR", id)
		return
	}
	if old := h.pipelines[id]; old != nil {
		h.deferDestroy(func() { h.destroyComputePipelineImmediate(old) })
		delete(h.pipelines, id)
	}

	mod, err := spirv.CompileComputeWithOptions(desc.Compute.IR, spirv.CompileOptions{
		PreciseMath: desc.PreciseMath,
	})
	if err != nil {
		h.fail(driver.GPUErrorShaderCompile, "CreateComputePipeline %d: SPIR-V compile failed: %v", id, err)
		return
	}
	if mod.UsesRayQuery && !h.hasRayQuery {
		h.fail(driver.GPUErrorUnsupported, "CreateComputePipeline %d: shader uses ray queries, which this Vulkan device does not support", id)
		return
	}

	// Validate workgroup size against device limits.
	lim := h.props.limits
	if lim.maxComputeWorkGroupSize[0] > 0 && (mod.WorkgroupSize[0] > lim.maxComputeWorkGroupSize[0] ||
		mod.WorkgroupSize[1] > lim.maxComputeWorkGroupSize[1] ||
		mod.WorkgroupSize[2] > lim.maxComputeWorkGroupSize[2]) {
		h.fail(driver.GPUErrorInvalidDescriptor, "CreateComputePipeline %d: workgroup size %v exceeds device limit %v", id, mod.WorkgroupSize, lim.maxComputeWorkGroupSize)
		return
	}
	if lim.maxComputeWorkGroupInvocations > 0 &&
		uint64(mod.WorkgroupSize[0])*uint64(mod.WorkgroupSize[1])*uint64(mod.WorkgroupSize[2]) > uint64(lim.maxComputeWorkGroupInvocations) {
		h.fail(driver.GPUErrorInvalidDescriptor, "CreateComputePipeline %d: workgroup invocations exceed device limit %d", id, lim.maxComputeWorkGroupInvocations)
		return
	}

	smInfo := vkShaderModuleCreateInfo{
		sType:    vkStructShaderModuleCreateInfo,
		codeSize: uintptr(len(mod.Words) * 4),
		pCode:    uintptr(unsafe.Pointer(&mod.Words[0])),
	}
	var shaderMod uint64
	r := int32(vkCall(h.fn.createShaderMod, h.device, uintptr(unsafe.Pointer(&smInfo)), 0, uintptr(unsafe.Pointer(&shaderMod))))
	runtime.KeepAlive(mod.Words)
	runtime.KeepAlive(&smInfo)
	if r != vkSuccess || shaderMod == 0 {
		h.fail(driver.GPUErrorShaderCompile, "CreateComputePipeline %d: vkCreateShaderModule failed (VkResult %d)", id, r)
		return
	}
	defer vkCall(h.fn.destroyShaderMod, h.device, uintptr(shaderMod), 0)

	var setLayouts []uint64
	var ownedDSLs []uint64
	if len(desc.Layouts) > 0 {
		setLayouts = make([]uint64, len(desc.Layouts))
		for i, lid := range desc.Layouts {
			l := h.layouts[lid]
			if l == nil {
				h.fail(driver.GPUErrorInvalidDescriptor, "CreateComputePipeline %d: bind group layout %d does not exist", id, lid)
				return
			}
			setLayouts[i] = l.handle
		}
	} else if len(mod.Bindings) > 0 {
		// Synthesize descriptor set layouts directly from SPIR-V reflection when Layouts is empty.
		maxGroup := uint32(0)
		byGroup := map[uint32][]vkDescriptorSetLayoutBinding{}
		for _, b := range mod.Bindings {
			if b.Group > maxGroup {
				maxGroup = b.Group
			}
			byGroup[b.Group] = append(byGroup[b.Group], vkDescriptorSetLayoutBinding{
				binding:         b.Binding,
				descriptorType:  vkDescriptorTypeForShaderKind(b.Kind),
				descriptorCount: 1,
				stageFlags:      vkShaderStageComputeBit,
			})
		}
		setLayouts = make([]uint64, maxGroup+1)
		for g := uint32(0); g <= maxGroup; g++ {
			bs := byGroup[g]
			ci := vkDescriptorSetLayoutCreateInfo{
				sType:        vkStructDescriptorSetLayoutCreateInfo,
				bindingCount: uint32(len(bs)),
			}
			if len(bs) > 0 {
				ci.pBindings = uintptr(unsafe.Pointer(&bs[0]))
			}
			var dsl uint64
			r := int32(vkCall(h.fn.createDescSetLay, h.device, uintptr(unsafe.Pointer(&ci)), 0, uintptr(unsafe.Pointer(&dsl))))
			runtime.KeepAlive(bs)
			runtime.KeepAlive(&ci)
			if r != vkSuccess || dsl == 0 {
				for _, d := range ownedDSLs {
					vkCall(h.fn.destroyDescSetLay, h.device, uintptr(d), 0)
				}
				h.fail(driver.GPUErrorFailed, "CreateComputePipeline %d: synthesized vkCreateDescriptorSetLayout failed (VkResult %d)", id, r)
				return
			}
			setLayouts[g] = dsl
			ownedDSLs = append(ownedDSLs, dsl)
		}
	}

	plInfo := vkPipelineLayoutCreateInfo{
		sType:          vkStructPipelineLayoutCreateInfo,
		setLayoutCount: uint32(len(setLayouts)),
	}
	if len(setLayouts) > 0 {
		plInfo.pSetLayouts = uintptr(unsafe.Pointer(&setLayouts[0]))
	}
	var pipeLayout uint64
	r = int32(vkCall(h.fn.createPipeLayout, h.device, uintptr(unsafe.Pointer(&plInfo)), 0, uintptr(unsafe.Pointer(&pipeLayout))))
	runtime.KeepAlive(setLayouts)
	runtime.KeepAlive(&plInfo)
	if r != vkSuccess || pipeLayout == 0 {
		for _, d := range ownedDSLs {
			vkCall(h.fn.destroyDescSetLay, h.device, uintptr(d), 0)
		}
		h.fail(driver.GPUErrorFailed, "CreateComputePipeline %d: vkCreatePipelineLayout failed (VkResult %d)", id, r)
		return
	}

	// Load VkPipelineCache from explicit BlobCache or default disk cache.
	blobCache := desc.BlobCache
	cacheKey := desc.CacheKey
	if blobCache == nil {
		blobCache = h.diskCache
		cacheKey = spirvCacheKey(mod.Words, mod.EntryPoint, desc.PreciseMath)
	}
	var cachedBytes []byte
	cacheHit := false
	if blobCache != nil && cacheKey != "" {
		if b, ok := blobCache.GetBackendBlob(cacheKey, "vulkan"); ok && len(b) > 0 {
			cachedBytes = b
			cacheHit = true
		}
	}
	var pipeCache uint64
	pcInfo := vkPipelineCacheCreateInfo{
		sType:           vkStructPipelineCacheCreateInfo,
		initialDataSize: uintptr(len(cachedBytes)),
	}
	if len(cachedBytes) > 0 {
		pcInfo.pInitialData = uintptr(unsafe.Pointer(&cachedBytes[0]))
	}
	if int32(vkCall(h.fn.createPipeCache, h.device, uintptr(unsafe.Pointer(&pcInfo)), 0, uintptr(unsafe.Pointer(&pipeCache)))) != vkSuccess {
		pipeCache = 0
		cacheHit = false
	}
	runtime.KeepAlive(cachedBytes)
	runtime.KeepAlive(&pcInfo)
	if pipeCache != 0 {
		defer vkCall(h.fn.destroyPipeCache, h.device, uintptr(pipeCache), 0)
	}

	entryCStr := cstr(mod.EntryPoint)
	cpInfo := vkComputePipelineCreateInfo{
		sType: vkStructComputePipelineCreateInfo,
		stage: vkPipelineShaderStageCreateInfo{
			sType:  vkStructPipelineShaderStageCreateInfo,
			stage:  vkShaderStageComputeBit,
			module: shaderMod,
			pName:  entryCStr,
		},
		layout:            pipeLayout,
		basePipelineIndex: -1,
	}
	var pipeline uint64
	r = int32(vkCall(h.fn.createComputePipe, h.device, uintptr(pipeCache), 1, uintptr(unsafe.Pointer(&cpInfo)), 0, uintptr(unsafe.Pointer(&pipeline))))
	runtime.KeepAlive(entryCStr)
	runtime.KeepAlive(&cpInfo)
	if r != vkSuccess || pipeline == 0 {
		vkCall(h.fn.destroyPipeLayout, h.device, uintptr(pipeLayout), 0)
		for _, d := range ownedDSLs {
			vkCall(h.fn.destroyDescSetLay, h.device, uintptr(d), 0)
		}
		h.fail(driver.GPUErrorShaderCompile, "CreateComputePipeline %d (%q): vkCreateComputePipelines failed (VkResult %d)", id, mod.EntryPoint, r)
		return
	}

	// Persist pipeline cache blob on miss.
	if !cacheHit && pipeCache != 0 && blobCache != nil && cacheKey != "" {
		var dataSize uintptr
		if int32(vkCall(h.fn.getPipeCacheData, h.device, uintptr(pipeCache), uintptr(unsafe.Pointer(&dataSize)), 0)) == vkSuccess && dataSize > 0 && dataSize <= (32<<20) {
			buf := make([]byte, dataSize)
			if int32(vkCall(h.fn.getPipeCacheData, h.device, uintptr(pipeCache), uintptr(unsafe.Pointer(&dataSize)), uintptr(unsafe.Pointer(&buf[0])))) == vkSuccess && dataSize > 0 {
				_ = blobCache.PutBackendBlob(cacheKey, "vulkan", buf[:dataSize])
			}
		}
	}

	h.pipelines[id] = &vkComputePipeline{
		layout:    pipeLayout,
		pipeline:  pipeline,
		ownedDSLs: ownedDSLs,
		setCount:  uint32(len(setLayouts)),
		workgroup: mod.WorkgroupSize,
	}
}
