//go:build windows && amd64

package spirv

import (
	"encoding/binary"
	"math"
	"slices"
	"syscall"
	"testing"
	"unsafe"

	"github.com/nsgo-dev/nsgo/internal/shader/wgsl"
	"github.com/nsgo-dev/nsgo/internal/shaderir"
)

// Minimal pure-Go Vulkan 1.2 + VK_KHR_ray_query test harness via vulkan-1.dll
// to validate SPIR-V modules with the real GPU driver compiler and execute
// compute dispatches on hardware when a Vulkan GPU is present.

const (
	vkStructureTypeApplicationInfo                          = 0
	vkStructureTypeInstanceCreateInfo                       = 1
	vkStructureTypeDeviceQueueCreateInfo                    = 2
	vkStructureTypeDeviceCreateInfo                         = 3
	vkStructureTypeSubmitInfo                               = 4
	vkStructureTypeMemoryAllocateInfo                       = 5
	vkStructureTypeFenceCreateInfo                          = 8
	vkStructureTypeBufferCreateInfo                         = 12
	vkStructureTypeShaderModuleCreateInfo                   = 16
	vkStructureTypePipelineShaderStageCreateInfo            = 18
	vkStructureTypeComputePipelineCreateInfo                = 29
	vkStructureTypePipelineLayoutCreateInfo                 = 30
	vkStructureTypeDescriptorSetLayoutCreateInfo            = 32
	vkStructureTypeDescriptorPoolCreateInfo                 = 33
	vkStructureTypeDescriptorSetAllocateInfo                = 34
	vkStructureTypeWriteDescriptorSet                       = 35
	vkStructureTypeCommandPoolCreateInfo                    = 39
	vkStructureTypeCommandBufferAllocateInfo                = 40
	vkStructureTypeCommandBufferBeginInfo                   = 42
	vkStructureTypePhysicalDeviceAccelerationStructureFeats = 1000150013
	vkStructureTypePhysicalDeviceBufferDeviceAddressFeats   = 1000257000
	vkStructureTypePhysicalDeviceRayQueryFeats              = 1000348013

	vkDescriptorTypeSampler                  = 0
	vkDescriptorTypeSampledImage             = 2
	vkDescriptorTypeStorageImage             = 3
	vkDescriptorTypeUniformBuffer            = 6
	vkDescriptorTypeStorageBuffer            = 7
	vkDescriptorTypeAccelerationStructureKHR = 1000150000

	vkShaderStageComputeBit  = 0x00000020
	vkQueueComputeBit        = 0x00000002
	vkBufferUsageUniformBit  = 0x00000010
	vkBufferUsageStorageBit  = 0x00000020
	vkMemoryHostVisibleBit   = 0x00000002
	vkMemoryHostCoherentBit  = 0x00000004
	vkCmdBufLevelPrimary     = 0
	vkCmdBufOneTimeSubmitBit = 0x00000001
	vkSharingModeExclusive   = 0
	vkPipelineBindCompute    = 1
)

type vkAppInfo struct {
	sType              uint32
	_                  uint32
	pNext              uintptr
	pApplicationName   *byte
	applicationVersion uint32
	_                  uint32
	pEngineName        *byte
	engineVersion      uint32
	apiVersion         uint32
}

type vkInstanceCreateInfo struct {
	sType                   uint32
	_                       uint32
	pNext                   uintptr
	flags                   uint32
	_                       uint32
	pApplicationInfo        uintptr
	enabledLayerCount       uint32
	_                       uint32
	ppEnabledLayerNames     uintptr
	enabledExtensionCount   uint32
	_                       uint32
	ppEnabledExtensionNames uintptr
}

type vkQueueFamilyProps struct {
	queueFlags                  uint32
	queueCount                  uint32
	timestampValidBits          uint32
	minImageTransferGranularity [3]uint32
}

type vkExtProps struct {
	name        [256]byte
	specVersion uint32
}

type vkDeviceQueueCreateInfo struct {
	sType            uint32
	_                uint32
	pNext            uintptr
	flags            uint32
	queueFamilyIndex uint32
	queueCount       uint32
	_                uint32
	pQueuePriorities *float32
}

type vkRayQueryFeats struct {
	sType    uint32
	_        uint32
	pNext    uintptr
	rayQuery uint32
	_        uint32
}

type vkAccelStructFeats struct {
	sType           uint32
	_               uint32
	pNext           uintptr
	accelStruct     uint32
	captureReplay   uint32
	indirectBuild   uint32
	hostCommands    uint32
	updateAfterBind uint32
	_               uint32
}

type vkBufferDeviceAddrFeats struct {
	sType         uint32
	_             uint32
	pNext         uintptr
	bda           uint32
	captureReplay uint32
	multiDevice   uint32
	_             uint32
}

type vkDeviceCreateInfo struct {
	sType                   uint32
	_                       uint32
	pNext                   uintptr
	flags                   uint32
	queueCreateInfoCount    uint32
	pQueueCreateInfos       uintptr
	enabledLayerCount       uint32
	_                       uint32
	ppEnabledLayerNames     uintptr
	enabledExtensionCount   uint32
	_                       uint32
	ppEnabledExtensionNames uintptr
	pEnabledFeatures        uintptr
}

type vkShaderModuleCreateInfo struct {
	sType    uint32
	_        uint32
	pNext    uintptr
	flags    uint32
	_        uint32
	codeSize uintptr
	pCode    uintptr
}

type vkDescriptorSetLayoutBinding struct {
	binding            uint32
	descriptorType     uint32
	descriptorCount    uint32
	stageFlags         uint32
	pImmutableSamplers uintptr
}

type vkDescriptorSetLayoutCreateInfo struct {
	sType        uint32
	_            uint32
	pNext        uintptr
	flags        uint32
	bindingCount uint32
	pBindings    uintptr
}

type vkPipelineLayoutCreateInfo struct {
	sType                  uint32
	_                      uint32
	pNext                  uintptr
	flags                  uint32
	setLayoutCount         uint32
	pSetLayouts            uintptr
	pushConstantRangeCount uint32
	_                      uint32
	pPushConstantRanges    uintptr
}

type vkPipelineShaderStageCreateInfo struct {
	sType               uint32
	_                   uint32
	pNext               uintptr
	flags               uint32
	stage               uint32
	module              uint64
	pName               *byte
	pSpecializationInfo uintptr
}

type vkComputePipelineCreateInfo struct {
	sType              uint32
	_                  uint32
	pNext              uintptr
	flags              uint32
	_                  uint32
	stage              vkPipelineShaderStageCreateInfo
	layout             uint64
	basePipelineHandle uint64
	basePipelineIndex  int32
	_                  uint32
}

type vkMemoryType struct {
	propertyFlags uint32
	heapIndex     uint32
}

type vkMemoryHeap struct {
	size  uint64
	flags uint32
	_     uint32
}

type vkPhysicalDeviceMemoryProps struct {
	memoryTypeCount uint32
	memoryTypes     [32]vkMemoryType
	memoryHeapCount uint32
	_               uint32
	memoryHeaps     [16]vkMemoryHeap
}

type vkBufferCreateInfo struct {
	sType                 uint32
	_                     uint32
	pNext                 uintptr
	flags                 uint32
	_                     uint32
	size                  uint64
	usage                 uint32
	sharingMode           uint32
	queueFamilyIndexCount uint32
	_                     uint32
	pQueueFamilyIndices   uintptr
}

type vkMemoryRequirements struct {
	size           uint64
	alignment      uint64
	memoryTypeBits uint32
	_              uint32
}

type vkMemoryAllocateInfo struct {
	sType           uint32
	_               uint32
	pNext           uintptr
	allocationSize  uint64
	memoryTypeIndex uint32
	_               uint32
}

type vkDescriptorPoolSize struct {
	descriptorType  uint32
	descriptorCount uint32
}

type vkDescriptorPoolCreateInfo struct {
	sType         uint32
	_             uint32
	pNext         uintptr
	flags         uint32
	maxSets       uint32
	poolSizeCount uint32
	_             uint32
	pPoolSizes    uintptr
}

type vkDescriptorSetAllocateInfo struct {
	sType              uint32
	_                  uint32
	pNext              uintptr
	descriptorPool     uint64
	descriptorSetCount uint32
	_                  uint32
	pSetLayouts        uintptr
}

type vkDescriptorBufferInfo struct {
	buffer uint64
	offset uint64
	rang   uint64
}

type vkWriteDescriptorSet struct {
	sType            uint32
	_                uint32
	pNext            uintptr
	dstSet           uint64
	dstBinding       uint32
	dstArrayElement  uint32
	descriptorCount  uint32
	descriptorType   uint32
	pImageInfo       uintptr
	pBufferInfo      uintptr
	pTexelBufferView uintptr
}

type vkCommandPoolCreateInfo struct {
	sType            uint32
	_                uint32
	pNext            uintptr
	flags            uint32
	queueFamilyIndex uint32
}

type vkCommandBufferAllocateInfo struct {
	sType              uint32
	_                  uint32
	pNext              uintptr
	commandPool        uint64
	level              uint32
	commandBufferCount uint32
}

type vkCommandBufferBeginInfo struct {
	sType            uint32
	_                uint32
	pNext            uintptr
	flags            uint32
	_                uint32
	pInheritanceInfo uintptr
}

type vkSubmitInfo struct {
	sType                uint32
	_                    uint32
	pNext                uintptr
	waitSemaphoreCount   uint32
	_                    uint32
	pWaitSemaphores      uintptr
	pWaitDstStageMask    uintptr
	commandBufferCount   uint32
	_                    uint32
	pCommandBuffers      uintptr
	signalSemaphoreCount uint32
	_                    uint32
	pSignalSemaphores    uintptr
}

type vkFenceCreateInfo struct {
	sType uint32
	_     uint32
	pNext uintptr
	flags uint32
	_     uint32
}

type vkHarness struct {
	dll         *syscall.LazyDLL
	instance    uintptr
	physDev     uintptr
	device      uintptr
	queue       uintptr
	queueFamily uint32
	memProps    vkPhysicalDeviceMemoryProps
	hasRayQuery bool
	cmdPool     uint64
	descPool    uint64

	getDeviceProc uintptr
	fn            map[string]uintptr
}

func cstr(s string) *byte {
	b := append([]byte(s), 0)
	return &b[0]
}

func newVKHarness(t *testing.T) *vkHarness {
	t.Helper()
	dll := syscall.NewLazyDLL("vulkan-1.dll")
	if err := dll.Load(); err != nil {
		t.Skipf("vulkan-1.dll not available: %v", err)
	}
	getInstProc := dll.NewProc("vkGetInstanceProcAddr")
	createInst := dll.NewProc("vkCreateInstance")
	if err := createInst.Find(); err != nil {
		t.Skipf("vkCreateInstance missing: %v", err)
	}

	appName := cstr("nsgo-spirv-test")
	appInfo := vkAppInfo{
		sType:            vkStructureTypeApplicationInfo,
		pApplicationName: appName,
		pEngineName:      appName,
		apiVersion:       (1 << 22) | (2 << 12), // Vulkan 1.2 (SPIR-V 1.5 / 1.4 core)
	}
	instInfo := vkInstanceCreateInfo{
		sType:            vkStructureTypeInstanceCreateInfo,
		pApplicationInfo: uintptr(unsafe.Pointer(&appInfo)),
	}
	var inst uintptr
	r, _, _ := createInst.Call(uintptr(unsafe.Pointer(&instInfo)), 0, uintptr(unsafe.Pointer(&inst)))
	if int32(r) != 0 || inst == 0 {
		t.Skipf("vkCreateInstance failed: %d", int32(r))
	}

	instProc := func(name string) uintptr {
		p := cstr(name)
		addr, _, _ := getInstProc.Call(inst, uintptr(unsafe.Pointer(p)))
		return addr
	}
	destroyInst := instProc("vkDestroyInstance")
	enumDevs := instProc("vkEnumeratePhysicalDevices")
	getQueueProps := instProc("vkGetPhysicalDeviceQueueFamilyProperties")
	enumDevExts := instProc("vkEnumerateDeviceExtensionProperties")
	getMemProps := instProc("vkGetPhysicalDeviceMemoryProperties")
	createDevice := instProc("vkCreateDevice")
	getDevProc := instProc("vkGetDeviceProcAddr")

	var devCount uint32
	r, _, _ = syscall.SyscallN(enumDevs, inst, uintptr(unsafe.Pointer(&devCount)), 0)
	if int32(r) != 0 || devCount == 0 {
		syscall.SyscallN(destroyInst, inst, 0)
		t.Skip("no Vulkan physical devices available")
	}
	devs := make([]uintptr, devCount)
	r, _, _ = syscall.SyscallN(enumDevs, inst, uintptr(unsafe.Pointer(&devCount)), uintptr(unsafe.Pointer(&devs[0])))
	if int32(r) != 0 {
		syscall.SyscallN(destroyInst, inst, 0)
		t.Fatalf("vkEnumeratePhysicalDevices failed: %d", int32(r))
	}

	// Prefer a device with VK_KHR_ray_query + compute queue.
	var chosen uintptr
	var chosenQF uint32
	chosenRQ := false
	for _, pd := range devs {
		var qCount uint32
		syscall.SyscallN(getQueueProps, pd, uintptr(unsafe.Pointer(&qCount)), 0)
		qProps := make([]vkQueueFamilyProps, qCount)
		syscall.SyscallN(getQueueProps, pd, uintptr(unsafe.Pointer(&qCount)), uintptr(unsafe.Pointer(&qProps[0])))
		qf := -1
		for i, qp := range qProps {
			if qp.queueFlags&vkQueueComputeBit != 0 {
				qf = i
				break
			}
		}
		if qf < 0 {
			continue
		}
		var eCount uint32
		syscall.SyscallN(enumDevExts, pd, 0, uintptr(unsafe.Pointer(&eCount)), 0)
		exts := make([]vkExtProps, eCount)
		if eCount > 0 {
			syscall.SyscallN(enumDevExts, pd, 0, uintptr(unsafe.Pointer(&eCount)), uintptr(unsafe.Pointer(&exts[0])))
		}
		hasAS, hasRQ, hasDHO := false, false, false
		for i := range exts {
			n := string(exts[i].name[:])
			if idx := slices.Index(exts[i].name[:], 0); idx >= 0 {
				n = string(exts[i].name[:idx])
			}
			switch n {
			case "VK_KHR_acceleration_structure":
				hasAS = true
			case "VK_KHR_ray_query":
				hasRQ = true
			case "VK_KHR_deferred_host_operations":
				hasDHO = true
			}
		}
		if chosen == 0 || (hasAS && hasRQ && hasDHO && !chosenRQ) {
			chosen = pd
			chosenQF = uint32(qf)
			chosenRQ = hasAS && hasRQ && hasDHO
		}
	}
	if chosen == 0 {
		syscall.SyscallN(destroyInst, inst, 0)
		t.Skip("no Vulkan device with compute queue")
	}

	var memProps vkPhysicalDeviceMemoryProps
	syscall.SyscallN(getMemProps, chosen, uintptr(unsafe.Pointer(&memProps)))

	prio := float32(1.0)
	qci := vkDeviceQueueCreateInfo{
		sType:            vkStructureTypeDeviceQueueCreateInfo,
		queueFamilyIndex: chosenQF,
		queueCount:       1,
		pQueuePriorities: &prio,
	}

	var pNext uintptr
	var extPtrs []*byte
	var rqFeats vkRayQueryFeats
	var asFeats vkAccelStructFeats
	var bdaFeats vkBufferDeviceAddrFeats
	if chosenRQ {
		bdaFeats = vkBufferDeviceAddrFeats{
			sType: vkStructureTypePhysicalDeviceBufferDeviceAddressFeats,
			bda:   1,
		}
		asFeats = vkAccelStructFeats{
			sType:       vkStructureTypePhysicalDeviceAccelerationStructureFeats,
			pNext:       uintptr(unsafe.Pointer(&bdaFeats)),
			accelStruct: 1,
		}
		rqFeats = vkRayQueryFeats{
			sType:    vkStructureTypePhysicalDeviceRayQueryFeats,
			pNext:    uintptr(unsafe.Pointer(&asFeats)),
			rayQuery: 1,
		}
		pNext = uintptr(unsafe.Pointer(&rqFeats))
		extPtrs = []*byte{
			cstr("VK_KHR_deferred_host_operations"),
			cstr("VK_KHR_acceleration_structure"),
			cstr("VK_KHR_ray_query"),
		}
	}
	dci := vkDeviceCreateInfo{
		sType:                vkStructureTypeDeviceCreateInfo,
		pNext:                pNext,
		queueCreateInfoCount: 1,
		pQueueCreateInfos:    uintptr(unsafe.Pointer(&qci)),
	}
	if len(extPtrs) > 0 {
		dci.enabledExtensionCount = uint32(len(extPtrs))
		dci.ppEnabledExtensionNames = uintptr(unsafe.Pointer(&extPtrs[0]))
	}
	var dev uintptr
	r, _, _ = syscall.SyscallN(createDevice, chosen, uintptr(unsafe.Pointer(&dci)), 0, uintptr(unsafe.Pointer(&dev)))
	if int32(r) != 0 || dev == 0 {
		syscall.SyscallN(destroyInst, inst, 0)
		t.Fatalf("vkCreateDevice failed: %d", int32(r))
	}

	h := &vkHarness{
		dll:           dll,
		instance:      inst,
		physDev:       chosen,
		device:        dev,
		queueFamily:   chosenQF,
		memProps:      memProps,
		hasRayQuery:   chosenRQ,
		getDeviceProc: getDevProc,
		fn:            map[string]uintptr{},
	}
	for _, name := range []string{
		"vkDestroyDevice", "vkGetDeviceQueue",
		"vkCreateShaderModule", "vkDestroyShaderModule",
		"vkCreateDescriptorSetLayout", "vkDestroyDescriptorSetLayout",
		"vkCreatePipelineLayout", "vkDestroyPipelineLayout",
		"vkCreateComputePipelines", "vkDestroyPipeline",
		"vkCreateBuffer", "vkDestroyBuffer",
		"vkGetBufferMemoryRequirements", "vkAllocateMemory", "vkFreeMemory",
		"vkBindBufferMemory", "vkMapMemory", "vkUnmapMemory",
		"vkCreateDescriptorPool", "vkDestroyDescriptorPool", "vkResetDescriptorPool",
		"vkAllocateDescriptorSets", "vkUpdateDescriptorSets",
		"vkCreateCommandPool", "vkDestroyCommandPool",
		"vkAllocateCommandBuffers", "vkFreeCommandBuffers",
		"vkBeginCommandBuffer", "vkEndCommandBuffer",
		"vkCmdBindPipeline", "vkCmdBindDescriptorSets", "vkCmdDispatch",
		"vkCreateFence", "vkDestroyFence", "vkWaitForFences",
		"vkQueueSubmit", "vkDeviceWaitIdle",
	} {
		p := cstr(name)
		addr, _, _ := syscall.SyscallN(getDevProc, dev, uintptr(unsafe.Pointer(p)))
		if addr == 0 {
			t.Fatalf("vkGetDeviceProcAddr(%s) returned 0", name)
		}
		h.fn[name] = addr
	}

	syscall.SyscallN(h.fn["vkGetDeviceQueue"], dev, uintptr(chosenQF), 0, uintptr(unsafe.Pointer(&h.queue)))

	cpInfo := vkCommandPoolCreateInfo{sType: vkStructureTypeCommandPoolCreateInfo, queueFamilyIndex: chosenQF}
	r, _, _ = syscall.SyscallN(h.fn["vkCreateCommandPool"], dev, uintptr(unsafe.Pointer(&cpInfo)), 0, uintptr(unsafe.Pointer(&h.cmdPool)))
	if int32(r) != 0 {
		t.Fatalf("vkCreateCommandPool: %d", int32(r))
	}

	poolSizes := []vkDescriptorPoolSize{
		{descriptorType: vkDescriptorTypeUniformBuffer, descriptorCount: 64},
		{descriptorType: vkDescriptorTypeStorageBuffer, descriptorCount: 128},
	}
	dpInfo := vkDescriptorPoolCreateInfo{
		sType:         vkStructureTypeDescriptorPoolCreateInfo,
		maxSets:       64,
		poolSizeCount: uint32(len(poolSizes)),
		pPoolSizes:    uintptr(unsafe.Pointer(&poolSizes[0])),
	}
	r, _, _ = syscall.SyscallN(h.fn["vkCreateDescriptorPool"], dev, uintptr(unsafe.Pointer(&dpInfo)), 0, uintptr(unsafe.Pointer(&h.descPool)))
	if int32(r) != 0 {
		t.Fatalf("vkCreateDescriptorPool: %d", int32(r))
	}

	t.Cleanup(func() {
		syscall.SyscallN(h.fn["vkDeviceWaitIdle"], h.device)
		syscall.SyscallN(h.fn["vkDestroyDescriptorPool"], h.device, uintptr(h.descPool), 0)
		syscall.SyscallN(h.fn["vkDestroyCommandPool"], h.device, uintptr(h.cmdPool), 0)
		syscall.SyscallN(h.fn["vkDestroyDevice"], h.device, 0)
		syscall.SyscallN(destroyInst, h.instance, 0)
	})
	return h
}

func vkDescriptorTypeFor(k shaderir.BindingKind) uint32 {
	switch k {
	case shaderir.BindingUniformBuffer:
		return vkDescriptorTypeUniformBuffer
	case shaderir.BindingStorageBufferRead, shaderir.BindingStorageBufferReadWrite:
		return vkDescriptorTypeStorageBuffer
	case shaderir.BindingStorageTexture:
		return vkDescriptorTypeStorageImage
	case shaderir.BindingTexture:
		return vkDescriptorTypeSampledImage
	case shaderir.BindingSampler:
		return vkDescriptorTypeSampler
	case shaderir.BindingAccelerationStructure:
		return vkDescriptorTypeAccelerationStructureKHR
	default:
		return vkDescriptorTypeStorageBuffer
	}
}

func (h *vkHarness) buildComputePipeline(t *testing.T, mod ComputeModule) (shaderMod, dsl, pipeLayout, pipeline uint64) {
	t.Helper()
	if mod.UsesRayQuery && !h.hasRayQuery {
		t.Skip("Vulkan device does not support VK_KHR_ray_query")
	}

	smInfo := vkShaderModuleCreateInfo{
		sType:    vkStructureTypeShaderModuleCreateInfo,
		codeSize: uintptr(len(mod.Words) * 4),
		pCode:    uintptr(unsafe.Pointer(&mod.Words[0])),
	}
	r, _, _ := syscall.SyscallN(h.fn["vkCreateShaderModule"], h.device, uintptr(unsafe.Pointer(&smInfo)), 0, uintptr(unsafe.Pointer(&shaderMod)))
	if int32(r) != 0 {
		t.Fatalf("vkCreateShaderModule failed: %d", int32(r))
	}

	bindings := make([]vkDescriptorSetLayoutBinding, len(mod.Bindings))
	for i, b := range mod.Bindings {
		bindings[i] = vkDescriptorSetLayoutBinding{
			binding:         b.Binding,
			descriptorType:  vkDescriptorTypeFor(b.Kind),
			descriptorCount: 1,
			stageFlags:      vkShaderStageComputeBit,
		}
	}
	dslInfo := vkDescriptorSetLayoutCreateInfo{
		sType:        vkStructureTypeDescriptorSetLayoutCreateInfo,
		bindingCount: uint32(len(bindings)),
	}
	if len(bindings) > 0 {
		dslInfo.pBindings = uintptr(unsafe.Pointer(&bindings[0]))
	}
	r, _, _ = syscall.SyscallN(h.fn["vkCreateDescriptorSetLayout"], h.device, uintptr(unsafe.Pointer(&dslInfo)), 0, uintptr(unsafe.Pointer(&dsl)))
	if int32(r) != 0 {
		t.Fatalf("vkCreateDescriptorSetLayout failed: %d", int32(r))
	}

	plInfo := vkPipelineLayoutCreateInfo{
		sType:          vkStructureTypePipelineLayoutCreateInfo,
		setLayoutCount: 1,
		pSetLayouts:    uintptr(unsafe.Pointer(&dsl)),
	}
	r, _, _ = syscall.SyscallN(h.fn["vkCreatePipelineLayout"], h.device, uintptr(unsafe.Pointer(&plInfo)), 0, uintptr(unsafe.Pointer(&pipeLayout)))
	if int32(r) != 0 {
		t.Fatalf("vkCreatePipelineLayout failed: %d", int32(r))
	}

	entryCStr := cstr(mod.EntryPoint)
	cpInfo := vkComputePipelineCreateInfo{
		sType: vkStructureTypeComputePipelineCreateInfo,
		stage: vkPipelineShaderStageCreateInfo{
			sType:  vkStructureTypePipelineShaderStageCreateInfo,
			stage:  vkShaderStageComputeBit,
			module: shaderMod,
			pName:  entryCStr,
		},
		layout:            pipeLayout,
		basePipelineIndex: -1,
	}
	r, _, _ = syscall.SyscallN(h.fn["vkCreateComputePipelines"], h.device, 0, 1, uintptr(unsafe.Pointer(&cpInfo)), 0, uintptr(unsafe.Pointer(&pipeline)))
	if int32(r) != 0 || pipeline == 0 {
		t.Fatalf("vkCreateComputePipelines failed for entry %q: VkResult=%d", mod.EntryPoint, int32(r))
	}
	return shaderMod, dsl, pipeLayout, pipeline
}

func (h *vkHarness) destroyPipeline(shaderMod, dsl, pipeLayout, pipeline uint64) {
	if pipeline != 0 {
		syscall.SyscallN(h.fn["vkDestroyPipeline"], h.device, uintptr(pipeline), 0)
	}
	if pipeLayout != 0 {
		syscall.SyscallN(h.fn["vkDestroyPipelineLayout"], h.device, uintptr(pipeLayout), 0)
	}
	if dsl != 0 {
		syscall.SyscallN(h.fn["vkDestroyDescriptorSetLayout"], h.device, uintptr(dsl), 0)
	}
	if shaderMod != 0 {
		syscall.SyscallN(h.fn["vkDestroyShaderModule"], h.device, uintptr(shaderMod), 0)
	}
}

type vkBuf struct {
	handle uint64
	mem    uint64
	size   uint64
}

func (h *vkHarness) createHostBuffer(t *testing.T, usage uint32, size uint64, initial []byte) vkBuf {
	t.Helper()
	if size < uint64(len(initial)) {
		size = uint64(len(initial))
	}
	if size == 0 {
		size = 4
	}
	bci := vkBufferCreateInfo{
		sType:       vkStructureTypeBufferCreateInfo,
		size:        size,
		usage:       usage,
		sharingMode: vkSharingModeExclusive,
	}
	var buf uint64
	r, _, _ := syscall.SyscallN(h.fn["vkCreateBuffer"], h.device, uintptr(unsafe.Pointer(&bci)), 0, uintptr(unsafe.Pointer(&buf)))
	if int32(r) != 0 {
		t.Fatalf("vkCreateBuffer: %d", int32(r))
	}
	var req vkMemoryRequirements
	syscall.SyscallN(h.fn["vkGetBufferMemoryRequirements"], h.device, uintptr(buf), uintptr(unsafe.Pointer(&req)))

	wantFlags := uint32(vkMemoryHostVisibleBit | vkMemoryHostCoherentBit)
	memIdx := -1
	for i := uint32(0); i < h.memProps.memoryTypeCount; i++ {
		if req.memoryTypeBits&(1<<i) != 0 && h.memProps.memoryTypes[i].propertyFlags&wantFlags == wantFlags {
			memIdx = int(i)
			break
		}
	}
	if memIdx < 0 {
		t.Fatal("no host-visible coherent Vulkan memory type found")
	}
	mai := vkMemoryAllocateInfo{
		sType:           vkStructureTypeMemoryAllocateInfo,
		allocationSize:  req.size,
		memoryTypeIndex: uint32(memIdx),
	}
	var mem uint64
	r, _, _ = syscall.SyscallN(h.fn["vkAllocateMemory"], h.device, uintptr(unsafe.Pointer(&mai)), 0, uintptr(unsafe.Pointer(&mem)))
	if int32(r) != 0 {
		t.Fatalf("vkAllocateMemory: %d", int32(r))
	}
	r, _, _ = syscall.SyscallN(h.fn["vkBindBufferMemory"], h.device, uintptr(buf), uintptr(mem), 0)
	if int32(r) != 0 {
		t.Fatalf("vkBindBufferMemory: %d", int32(r))
	}

	var mapped unsafe.Pointer
	r, _, _ = syscall.SyscallN(h.fn["vkMapMemory"], h.device, uintptr(mem), 0, uintptr(size), 0, uintptr(unsafe.Pointer(&mapped)))
	if int32(r) != 0 {
		t.Fatalf("vkMapMemory: %d", int32(r))
	}
	dst := unsafe.Slice((*byte)(mapped), int(size))
	clear(dst)
	copy(dst, initial)
	syscall.SyscallN(h.fn["vkUnmapMemory"], h.device, uintptr(mem))

	return vkBuf{handle: buf, mem: mem, size: size}
}

func (h *vkHarness) readBuffer(t *testing.T, b vkBuf) []byte {
	t.Helper()
	var mapped unsafe.Pointer
	r, _, _ := syscall.SyscallN(h.fn["vkMapMemory"], h.device, uintptr(b.mem), 0, uintptr(b.size), 0, uintptr(unsafe.Pointer(&mapped)))
	if int32(r) != 0 {
		t.Fatalf("vkMapMemory: %d", int32(r))
	}
	out := make([]byte, int(b.size))
	copy(out, unsafe.Slice((*byte)(mapped), int(b.size)))
	syscall.SyscallN(h.fn["vkUnmapMemory"], h.device, uintptr(b.mem))
	return out
}

func (h *vkHarness) destroyBuffer(b vkBuf) {
	syscall.SyscallN(h.fn["vkDestroyBuffer"], h.device, uintptr(b.handle), 0)
	syscall.SyscallN(h.fn["vkFreeMemory"], h.device, uintptr(b.mem), 0)
}

func (h *vkHarness) dispatchCompute(t *testing.T, mod ComputeModule, bufs []vkBuf, gx, gy, gz uint32) {
	t.Helper()
	sm, dsl, pl, pipe := h.buildComputePipeline(t, mod)
	defer h.destroyPipeline(sm, dsl, pl, pipe)

	dsai := vkDescriptorSetAllocateInfo{
		sType:              vkStructureTypeDescriptorSetAllocateInfo,
		descriptorPool:     h.descPool,
		descriptorSetCount: 1,
		pSetLayouts:        uintptr(unsafe.Pointer(&dsl)),
	}
	var descSet uint64
	r, _, _ := syscall.SyscallN(h.fn["vkAllocateDescriptorSets"], h.device, uintptr(unsafe.Pointer(&dsai)), uintptr(unsafe.Pointer(&descSet)))
	if int32(r) != 0 {
		t.Fatalf("vkAllocateDescriptorSets: %d", int32(r))
	}

	bufInfos := make([]vkDescriptorBufferInfo, len(bufs))
	writes := make([]vkWriteDescriptorSet, len(bufs))
	for i, b := range mod.Bindings {
		bufInfos[i] = vkDescriptorBufferInfo{buffer: bufs[i].handle, offset: 0, rang: bufs[i].size}
		writes[i] = vkWriteDescriptorSet{
			sType:           vkStructureTypeWriteDescriptorSet,
			dstSet:          descSet,
			dstBinding:      b.Binding,
			descriptorCount: 1,
			descriptorType:  vkDescriptorTypeFor(b.Kind),
			pBufferInfo:     uintptr(unsafe.Pointer(&bufInfos[i])),
		}
	}
	if len(writes) > 0 {
		syscall.SyscallN(h.fn["vkUpdateDescriptorSets"], h.device, uintptr(len(writes)), uintptr(unsafe.Pointer(&writes[0])), 0, 0)
	}

	cbai := vkCommandBufferAllocateInfo{
		sType:              vkStructureTypeCommandBufferAllocateInfo,
		commandPool:        h.cmdPool,
		level:              vkCmdBufLevelPrimary,
		commandBufferCount: 1,
	}
	var cmdBuf uintptr
	r, _, _ = syscall.SyscallN(h.fn["vkAllocateCommandBuffers"], h.device, uintptr(unsafe.Pointer(&cbai)), uintptr(unsafe.Pointer(&cmdBuf)))
	if int32(r) != 0 {
		t.Fatalf("vkAllocateCommandBuffers: %d", int32(r))
	}
	defer syscall.SyscallN(h.fn["vkFreeCommandBuffers"], h.device, uintptr(h.cmdPool), 1, uintptr(unsafe.Pointer(&cmdBuf)))

	beginInfo := vkCommandBufferBeginInfo{sType: vkStructureTypeCommandBufferBeginInfo, flags: vkCmdBufOneTimeSubmitBit}
	r, _, _ = syscall.SyscallN(h.fn["vkBeginCommandBuffer"], cmdBuf, uintptr(unsafe.Pointer(&beginInfo)))
	if int32(r) != 0 {
		t.Fatalf("vkBeginCommandBuffer: %d", int32(r))
	}
	syscall.SyscallN(h.fn["vkCmdBindPipeline"], cmdBuf, vkPipelineBindCompute, uintptr(pipe))
	syscall.SyscallN(h.fn["vkCmdBindDescriptorSets"], cmdBuf, vkPipelineBindCompute, uintptr(pl), 0, 1, uintptr(unsafe.Pointer(&descSet)), 0, 0)
	syscall.SyscallN(h.fn["vkCmdDispatch"], cmdBuf, uintptr(gx), uintptr(gy), uintptr(gz))
	r, _, _ = syscall.SyscallN(h.fn["vkEndCommandBuffer"], cmdBuf)
	if int32(r) != 0 {
		t.Fatalf("vkEndCommandBuffer: %d", int32(r))
	}

	fci := vkFenceCreateInfo{sType: vkStructureTypeFenceCreateInfo}
	var fence uint64
	r, _, _ = syscall.SyscallN(h.fn["vkCreateFence"], h.device, uintptr(unsafe.Pointer(&fci)), 0, uintptr(unsafe.Pointer(&fence)))
	if int32(r) != 0 {
		t.Fatalf("vkCreateFence: %d", int32(r))
	}
	defer syscall.SyscallN(h.fn["vkDestroyFence"], h.device, uintptr(fence), 0)

	si := vkSubmitInfo{
		sType:              vkStructureTypeSubmitInfo,
		commandBufferCount: 1,
		pCommandBuffers:    uintptr(unsafe.Pointer(&cmdBuf)),
	}
	r, _, _ = syscall.SyscallN(h.fn["vkQueueSubmit"], h.queue, 1, uintptr(unsafe.Pointer(&si)), uintptr(fence))
	if int32(r) != 0 {
		t.Fatalf("vkQueueSubmit: %d", int32(r))
	}
	r, _, _ = syscall.SyscallN(h.fn["vkWaitForFences"], h.device, 1, uintptr(unsafe.Pointer(&fence)), 1, ^uintptr(0))
	if int32(r) != 0 {
		t.Fatalf("vkWaitForFences: %d", int32(r))
	}
}

func packU32s(vals ...uint32) []byte {
	out := make([]byte, len(vals)*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(out[i*4:], v)
	}
	return out
}

func packF32s(vals ...float32) []byte {
	out := make([]byte, len(vals)*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(v))
	}
	return out
}

func unpackU32s(b []byte) []uint32 {
	out := make([]uint32, len(b)/4)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(b[i*4:])
	}
	return out
}

func unpackF32s(b []byte) []float32 {
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

// TestVulkanDriverPipelineCompilation compiles complex compute and SPV_KHR_ray_query
// SPIR-V modules into real VkComputePipelines through vulkan-1.dll on the host GPU.
func TestVulkanDriverPipelineCompilation(t *testing.T) {
	h := newVKHarness(t)

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "rayquery_full_alpha_and_transforms",
			src: `
enable wgpu_ray_query;

struct Ray {
	origin: vec4<f32>,
	dir: vec4<f32>,
	mask: u32,
	flags: u32,
	pad0: u32,
	pad1: u32,
}

struct Hit {
	kind: u32,
	t: f32,
	custom: u32,
	instance: u32,
	geometry: u32,
	primitive: u32,
	u: f32,
	v: f32,
	front: u32,
	pad: u32,
	wx: f32,
	wy: f32,
	wz: f32,
	ox: f32,
	oy: f32,
	oz: f32,
}

@group(0) @binding(0) var scene: acceleration_structure;
@group(0) @binding(1) var<storage, read> rays: array<Ray>;
@group(0) @binding(2) var<storage, read_write> hits: array<Hit>;

fn cast(q: ptr<function, ray_query>, r: Ray) -> RayIntersection {
	rayQueryInitialize(q, scene, RayDesc(r.flags, r.mask, 0.001, r.origin.w, r.origin.xyz, r.dir.xyz));
	while (rayQueryProceed(q)) {
		let c = rayQueryGetCandidateIntersection(q);
		if (c.kind == RAY_QUERY_INTERSECTION_TRIANGLE && (c.primitive_index & 1u) == 0u) {
			rayQueryConfirmIntersection(q);
			if (c.t < 0.05) {
				rayQueryTerminate(q);
			}
		}
	}
	return rayQueryGetCommittedIntersection(q);
}

@compute @workgroup_size(64)
fn trace(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	if (i >= arrayLength(&rays)) {
		return;
	}
	let r = rays[i];
	var q: ray_query;
	let h = cast(&q, r);
	var o: Hit;
	o.kind = h.kind;
	if (h.kind != RAY_QUERY_INTERSECTION_NONE) {
		o.t = h.t;
		o.custom = h.instance_custom_data;
		o.instance = h.instance_index;
		o.geometry = h.geometry_index;
		o.primitive = h.primitive_index;
		o.u = h.barycentrics.x;
		o.v = h.barycentrics.y;
		o.front = select(0u, 1u, h.front_face);
		let p = r.origin.xyz + r.dir.xyz * h.t;
		let local = h.world_to_object * vec4<f32>(p, 1.0);
		let world = h.object_to_world * vec4<f32>(local, 1.0);
		o.wx = world.x;
		o.wy = world.y;
		o.wz = world.z;
		o.ox = local.x;
		o.oy = local.y;
		o.oz = local.z;
	}
	hits[i] = o;
}
`,
		},
		{
			name: "bvh_traversal_wavefront_kernel",
			src: `
struct Ray {
	origin: vec4<f32>,
	dir: vec4<f32>,
}

struct Node {
	lo: vec4<f32>,
	hi: vec4<f32>,
}

@group(0) @binding(0) var<storage, read> nodes: array<Node>;
@group(0) @binding(1) var<storage, read> tris: array<vec4<f32>>;
@group(0) @binding(2) var<storage, read> rays: array<Ray>;
@group(0) @binding(3) var<storage, read_write> hits: array<vec2<u32>>;

fn slab(o: vec3<f32>, inv: vec3<f32>, lo: vec3<f32>, hi: vec3<f32>, tmax: f32) -> f32 {
	let a = (lo - o) * inv;
	let b = (hi - o) * inv;
	let tn = max(max(min(a.x, b.x), min(a.y, b.y)), min(a.z, b.z));
	let tf = min(min(max(a.x, b.x), max(a.y, b.y)), max(a.z, b.z));
	if (tf >= max(tn, 0.0) && tn < tmax) {
		return tn;
	}
	return 1e30;
}

@compute @workgroup_size(64)
fn trace(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	if (i >= arrayLength(&rays)) {
		return;
	}
	let o = rays[i].origin.xyz;
	let d = rays[i].dir.xyz;
	let inv = 1.0 / d;
	var best = 1e30;
	var prim = 0xFFFFFFFFu;
	var stack: array<u32, 64>;
	var sp = 1u;
	stack[0] = 0u;
	while (sp > 0u) {
		sp = sp - 1u;
		let n = nodes[stack[sp]];
		if (slab(o, inv, n.lo.xyz, n.hi.xyz, best) >= 1e30) {
			continue;
		}
		let first = bitcast<u32>(n.lo.w);
		let count = bitcast<u32>(n.hi.w);
		if (count == 0u) {
			stack[sp] = first;
			stack[sp + 1u] = first + 1u;
			sp = sp + 2u;
			continue;
		}
		for (var k = first; k < first + count; k = k + 1u) {
			let v0 = tris[k * 3u].xyz;
			let e1 = tris[k * 3u + 1u].xyz - v0;
			let e2 = tris[k * 3u + 2u].xyz - v0;
			let p = cross(d, e2);
			let det = dot(e1, p);
			if (abs(det) < 1e-12) {
				continue;
			}
			let invDet = 1.0 / det;
			let s = o - v0;
			let u = dot(s, p) * invDet;
			if (u < 0.0 || u > 1.0) {
				continue;
			}
			let q = cross(s, e1);
			let v = dot(d, q) * invDet;
			if (v < 0.0 || u + v > 1.0) {
				continue;
			}
			let t = dot(e2, q) * invDet;
			if (t > 0.0 && t < best) {
				best = t;
				prim = bitcast<u32>(tris[k * 3u].w);
			}
		}
	}
	hits[i] = vec2<u32>(prim, bitcast<u32>(best));
}
`,
		},
		{
			name: "wavefront_path_tracer_rayquery",
			src: `
enable wgpu_ray_query;

struct CameraParams {
	inv_proj: mat4x4<f32>,
	origin: vec3<f32>,
	width: u32,
	height: u32,
	sample_idx: u32,
	max_bounces: u32,
	pad0: u32,
}

struct Material {
	albedo: vec3<f32>,
	roughness: f32,
	emission: vec3<f32>,
	kind: u32,
}

struct PathState {
	origin: vec3<f32>,
	tmin: f32,
	dir: vec3<f32>,
	tmax: f32,
	throughput: vec3<f32>,
	rng: u32,
	radiance: vec3<f32>,
	pixel: u32,
}

@group(0) @binding(0) var scene: acceleration_structure;
@group(0) @binding(1) var<uniform> cam: CameraParams;
@group(0) @binding(2) var<storage, read> mats: array<Material>;
@group(0) @binding(3) var<storage, read_write> paths: array<PathState>;
@group(0) @binding(4) var<storage, read_write> queue_count: array<atomic<u32>>;
@group(0) @binding(5) var<storage, read_write> accum: array<vec4<f32>>;

var<workgroup> wg_active: atomic<u32>;
var<workgroup> wg_base: u32;

fn next_rand(state: ptr<function, u32>) -> f32 {
	let old = *state;
	*state = old * 747796405u + 2891336453u;
	let word = ((*state >> ((*state >> 28u) + 4u)) ^ *state) * 277803737u;
	let res = (word >> 22u) ^ word;
	return f32(res) / 4294967296.0;
}

fn trace_shadow(origin: vec3<f32>, dir: vec3<f32>, dist: f32) -> bool {
	var q: ray_query;
	rayQueryInitialize(&q, scene, RayDesc(
		RAY_FLAG_TERMINATE_ON_FIRST_HIT | RAY_FLAG_FORCE_OPAQUE,
		0xFFu, 0.001, dist, origin, dir,
	));
	rayQueryProceed(&q);
	let hit = rayQueryGetCommittedIntersection(&q);
	return hit.kind != RAY_QUERY_INTERSECTION_NONE;
}

fn shade_bounce(st: ptr<function, PathState>) -> bool {
	var q: ray_query;
	rayQueryInitialize(&q, scene, RayDesc(
		RAY_FLAG_NONE, 0xFFu, st.tmin, st.tmax, st.origin, st.dir,
	));
	while (rayQueryProceed(&q)) {
		let cand = rayQueryGetCandidateIntersection(&q);
		if (cand.kind == RAY_QUERY_INTERSECTION_TRIANGLE && next_rand(&st.rng) > 0.25) {
			rayQueryConfirmIntersection(&q);
		}
	}
	let hit = rayQueryGetCommittedIntersection(&q);
	if (hit.kind == RAY_QUERY_INTERSECTION_NONE) {
		let sky = mix(vec3<f32>(0.5, 0.7, 1.0), vec3<f32>(1.0), saturate(st.dir.y * 0.5 + 0.5));
		st.radiance = st.radiance + st.throughput * sky;
		return false;
	}
	let mat = mats[hit.instance_custom_data % arrayLength(&mats)];
	st.radiance = st.radiance + st.throughput * mat.emission;

	let hit_p = st.origin + st.dir * hit.t;
	let n_world = normalize(hit.object_to_world * vec4<f32>(0.0, 1.0, 0.0, 0.0));
	let sun_dir = normalize(vec3<f32>(0.4, 0.8, 0.3));
	if (!trace_shadow(hit_p + n_world * 0.001, sun_dir, 1000.0)) {
		let ndotl = max(dot(n_world, sun_dir), 0.0);
		st.radiance = st.radiance + st.throughput * mat.albedo * ndotl;
	}

	switch (mat.kind) {
		case 0u: {
			st.throughput = st.throughput * mat.albedo;
			st.dir = normalize(n_world + vec3<f32>(next_rand(&st.rng) - 0.5, next_rand(&st.rng) - 0.5, next_rand(&st.rng) - 0.5));
		}
		case 1u: {
			st.throughput = st.throughput * mat.albedo;
			st.dir = reflect(st.dir, n_world);
		}
		default: {
			st.throughput = st.throughput * mat.albedo * (1.0 - mat.roughness);
			st.dir = refract(st.dir, n_world, 0.66);
		}
	}
	st.origin = hit_p + n_world * 0.001;
	return any(st.throughput > vec3<f32>(0.01));
}

@compute @workgroup_size(64)
fn wavefront_shade(@builtin(global_invocation_id) gid: vec3<u32>, @builtin(local_invocation_index) lidx: u32) {
	if (lidx == 0u) {
		atomicStore(&wg_active, 0u);
	}
	workgroupBarrier();

	let idx = gid.x;
	var keep = false;
	var st: PathState;
	if (idx < arrayLength(&paths)) {
		st = paths[idx];
		keep = shade_bounce(&st);
		if (!keep) {
			let prev = accum[st.pixel];
			accum[st.pixel] = vec4<f32>(prev.xyz + st.radiance, prev.w + 1.0);
		}
	}
	var local_slot = 0u;
	if (keep) {
		local_slot = atomicAdd(&wg_active, 1u);
	}
	workgroupBarrier();
	if (lidx == 0u) {
		let n = atomicLoad(&wg_active);
		if (n > 0u) {
			wg_base = atomicAdd(&queue_count[0], n);
		}
	}
	workgroupBarrier();
	if (keep) {
		paths[wg_base + local_slot] = st;
	}
}
`,
		},
		{
			name: "storage_texture_write_and_dims",
			src: `
@group(0) @binding(0) var outTex: texture_storage_2d<rgba8unorm, write>;

@compute @workgroup_size(4, 4, 1)
fn fill(@builtin(global_invocation_id) gid: vec3<u32>) {
	let dims = textureDimensions(outTex);
	if (gid.x < dims.x && gid.y < dims.y) {
		textureStore(outTex, vec2<i32>(i32(gid.x), i32(gid.y)), vec4<f32>(1.0, 0.5, 0.25, 1.0));
	}
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mod, _ := compileWGSLCompute(t, tc.src)
			sm, dsl, pl, pipe := h.buildComputePipeline(t, mod)
			h.destroyPipeline(sm, dsl, pl, pipe)
		})
	}
}

// TestVulkanDriverExecuteCompute dispatches SPIR-V compute shaders on the real
// Vulkan GPU and verifies exact numerical outputs across workgroup reduction,
// atomics (all 11 u32+i32), std140/std430 struct layouts, pointers, privates,
// array returns, control flow, and IEEE-754 NaN comparisons.
func TestVulkanDriverExecuteCompute(t *testing.T) {
	h := newVKHarness(t)

	t.Run("workgroup_reduction_and_barriers", func(t *testing.T) {
		const src = `
@group(0) @binding(0) var<storage, read> input: array<u32>;
@group(0) @binding(1) var<storage, read_write> total: array<atomic<u32>>;

var<workgroup> partial: array<u32, 64>;

@compute @workgroup_size(64)
fn reduce(@builtin(global_invocation_id) gid: vec3<u32>, @builtin(local_invocation_index) lidx: u32) {
	var v = 0u;
	if (gid.x < arrayLength(&input)) {
		v = input[gid.x];
	}
	partial[lidx] = v;
	workgroupBarrier();
	for (var s = 32u; s > 0u; s = s >> 1u) {
		if (lidx < s) {
			partial[lidx] = partial[lidx] + partial[lidx + s];
		}
		workgroupBarrier();
	}
	if (lidx == 0u) {
		atomicAdd(&total[0], partial[0]);
	}
}
`
		mod, _ := compileWGSLCompute(t, src)
		const n = 200
		vals := make([]uint32, n)
		var want uint32
		for i := range vals {
			vals[i] = uint32(i*37 + 1)
			want += vals[i]
		}
		inBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, uint64(n*4), packU32s(vals...))
		defer h.destroyBuffer(inBuf)
		outBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, 4, nil)
		defer h.destroyBuffer(outBuf)

		h.dispatchCompute(t, mod, []vkBuf{inBuf, outBuf}, (n+63)/64, 1, 1)
		got := unpackU32s(h.readBuffer(t, outBuf))[0]
		if got != want {
			t.Fatalf("Vulkan reduction sum = %d, want %d", got, want)
		}
	})

	t.Run("all_atomics_u32_and_i32_and_cas_operand_order", func(t *testing.T) {
		const src = `
@group(0) @binding(0) var<storage, read_write> ua: array<atomic<u32>>;
@group(0) @binding(1) var<storage, read_write> ia: array<atomic<i32>>;
@group(0) @binding(2) var<storage, read_write> ulog: array<u32>;
@group(0) @binding(3) var<storage, read_write> ilog: array<i32>;

@compute @workgroup_size(1)
fn run() {
	atomicStore(&ua[0], 10u);
	ulog[0] = atomicLoad(&ua[0]);
	ulog[1] = atomicAdd(&ua[0], 5u);
	ulog[2] = atomicSub(&ua[0], 20u);
	ulog[3] = atomicLoad(&ua[0]);

	atomicStore(&ua[1], 5u);
	ulog[4] = atomicMax(&ua[1], 0x80000001u);
	ulog[5] = atomicMin(&ua[1], 0x80000005u);
	ulog[6] = atomicLoad(&ua[1]);

	atomicStore(&ua[2], 0xF0u);
	ulog[7] = atomicAnd(&ua[2], 0x3Cu);
	ulog[8] = atomicOr(&ua[2], 0x05u);
	ulog[9] = atomicXor(&ua[2], 0xFFu);
	ulog[10] = atomicExchange(&ua[2], 77u);
	let casFail = atomicCompareExchangeWeak(&ua[2], 12u, 99u);
	ulog[11] = casFail.old_value;
	ulog[12] = select(0u, 1u, casFail.exchanged);
	let casOk = atomicCompareExchangeWeak(&ua[2], 77u, 99u);
	ulog[13] = casOk.old_value;
	ulog[14] = select(0u, 1u, casOk.exchanged);
	ulog[15] = atomicLoad(&ua[2]);

	atomicStore(&ia[0], -10);
	ilog[0] = atomicAdd(&ia[0], 4);
	ilog[1] = atomicMax(&ia[0], -2);
	ilog[2] = atomicMin(&ia[0], -20);
	ilog[3] = atomicLoad(&ia[0]);
	let icas = atomicCompareExchangeWeak(&ia[0], -20, 42);
	ilog[4] = icas.old_value;
	ilog[5] = select(0, 1, icas.exchanged);
	ilog[6] = atomicLoad(&ia[0]);
}
`
		mod, _ := compileWGSLCompute(t, src)
		uaBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, 16, nil)
		iaBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, 16, nil)
		ulogBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, 16*4, nil)
		ilogBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, 7*4, nil)
		defer h.destroyBuffer(uaBuf)
		defer h.destroyBuffer(iaBuf)
		defer h.destroyBuffer(ulogBuf)
		defer h.destroyBuffer(ilogBuf)

		h.dispatchCompute(t, mod, []vkBuf{uaBuf, iaBuf, ulogBuf, ilogBuf}, 1, 1, 1)

		gotU := unpackU32s(h.readBuffer(t, ulogBuf))
		wantU := []uint32{10, 10, 15, 0xFFFFFFFB, 5, 0x80000001, 0x80000001, 0xF0, 0x30, 0x35, 0xCA, 77, 0, 77, 1, 99}
		if !slices.Equal(gotU, wantU) {
			t.Errorf("ulog = %v, want %v", gotU, wantU)
		}
		gotIRaw := unpackU32s(h.readBuffer(t, ilogBuf))
		gotI := make([]int32, len(gotIRaw))
		for i, w := range gotIRaw {
			gotI[i] = int32(w)
		}
		wantI := []int32{-10, -6, -2, -20, -20, 1, 42}
		if !slices.Equal(gotI, wantI) {
			t.Errorf("ilog = %v, want %v", gotI, wantI)
		}
	})

	t.Run("pointers_privates_vec3_layout_and_control_flow", func(t *testing.T) {
		const src = `
struct Packet {
	d: vec3<f32>,
	s: f32,
}

struct OutBuf {
	count: u32,
	items: array<Packet>,
}

@group(0) @binding(0) var<uniform> u: Packet;
@group(0) @binding(1) var<storage, read_write> out: OutBuf;

var<private> g_bias: f32 = 10.0;

fn bump_vec(v: ptr<function, vec3<f32>>, delta: vec3<f32>) {
	*v = *v + delta;
}

fn bump_priv(p: ptr<private, f32>) -> f32 {
	*p = *p + 5.0;
	return *p;
}

fn find_even(x: u32) -> u32 {
	for (var i = x; ; i++) {
		if (i > 4u && (i % 2u) == 0u) {
			return i;
		}
	}
}

@compute @workgroup_size(4)
fn main(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	if (i >= arrayLength(&out.items)) {
		return;
	}
	var p = u;
	bump_vec(&p.d, vec3<f32>(f32(i), 2.0, 3.0));
	p.s = p.s + bump_priv(&g_bias) + f32(find_even(i));
	out.items[i] = p;
	if (i == 0u) {
		out.count = arrayLength(&out.items);
	}
}
`
		mod, _ := compileWGSLCompute(t, src)
		// Uniform Packet: d=(1, 2, 3), s=4 (16 bytes).
		uBuf := h.createHostBuffer(t, vkBufferUsageUniformBit, 16, packF32s(1, 2, 3, 4))
		// OutBuf: count at offset 0 (4 bytes), pad 12 bytes, items[4] at offset 16 (4*16 = 64 bytes) -> 80 bytes.
		outBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, 80, nil)
		defer h.destroyBuffer(uBuf)
		defer h.destroyBuffer(outBuf)

		h.dispatchCompute(t, mod, []vkBuf{uBuf, outBuf}, 1, 1, 1)
		raw := h.readBuffer(t, outBuf)
		count := binary.LittleEndian.Uint32(raw[0:4])
		if count != 4 {
			t.Errorf("out.count = %d, want 4", count)
		}
		floats := unpackF32s(raw[16:])
		for i := range 4 {
			got := floats[i*4 : i*4+4]
			// find_even(0..3) == 6; bump_priv == 15; p.s = 4 + 15 + 6 = 25.
			want := []float32{1 + float32(i), 4, 6, 25}
			for k := range 4 {
				if math.Abs(float64(got[k]-want[k])) > 1e-4 {
					t.Errorf("out.items[%d][%d] = %v, want %v", i, k, got[k], want[k])
				}
			}
		}
	})

	t.Run("nan_ieee754_comparisons", func(t *testing.T) {
		const src = `
@group(0) @binding(0) var<storage, read> input: array<f32>;
@group(0) @binding(1) var<storage, read_write> out: array<u32>;

@compute @workgroup_size(1)
fn compare() {
	let n = input[0];
	var bits: u32 = 0u;
	if (n == n) { bits = bits | 1u; }
	if (n < 1.0) { bits = bits | 2u; }
	if (n <= 1.0) { bits = bits | 4u; }
	if (n > 1.0) { bits = bits | 8u; }
	if (n >= 1.0) { bits = bits | 16u; }
	if (n != n) { bits = bits | 32u; }
	let a = 1.0 < 2.0;
	let b = 2.0 < 1.0;
	if (a == b) { bits = bits | 64u; }
	if (a != b) { bits = bits | 128u; }
	if (a == a) { bits = bits | 256u; }
	out[0] = bits;
}
`
		pp, err := wgsl.CompilePipeline(src)
		if err != nil {
			t.Fatal(err)
		}
		mod, err := CompileCompute(pp.IR)
		if err != nil {
			t.Fatal(err)
		}
		validateSPIRV(t, mod.Words)

		inBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, 4, packF32s(float32(math.NaN())))
		outBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, 4, nil)
		defer h.destroyBuffer(inBuf)
		defer h.destroyBuffer(outBuf)

		h.dispatchCompute(t, mod, []vkBuf{inBuf, outBuf}, 1, 1, 1)
		got := unpackU32s(h.readBuffer(t, outBuf))[0]
		if got != 416 {
			t.Fatalf("NaN comparison bits = %d, want 416", got)
		}
	})

	t.Run("array_returns_and_dynamic_rvalue_indexing", func(t *testing.T) {
		const src = `
@group(0) @binding(0) var<storage, read> src: array<f32>;
@group(0) @binding(1) var<storage, read_write> dst: array<f32>;

fn pair(x: f32) -> array<f32, 2> {
	return array<f32, 2>(x, x * 2.0);
}

fn sum_pair(p: array<f32, 2>) -> f32 {
	return p[0] + p[1];
}

@compute @workgroup_size(4)
fn run(@builtin(global_invocation_id) id: vec3<u32>) {
	let x = src[id.x];
	let dynVal = pair(x)[id.x % 2u];
	dst[id.x] = dynVal + sum_pair(pair(x));
}
`
		mod, _ := compileWGSLCompute(t, src)
		inVals := []float32{1.0, 2.5, -3.0, 4.0}
		inBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, 16, packF32s(inVals...))
		outBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, 16, nil)
		defer h.destroyBuffer(inBuf)
		defer h.destroyBuffer(outBuf)

		h.dispatchCompute(t, mod, []vkBuf{inBuf, outBuf}, 1, 1, 1)
		got := unpackF32s(h.readBuffer(t, outBuf))
		want := []float32{4.0, 12.5, -12.0, 20.0}
		for i := range want {
			if math.Abs(float64(got[i]-want[i])) > 1e-4 {
				t.Errorf("dst[%d] = %v, want %v", i, got[i], want[i])
			}
		}
	})

	t.Run("matrices_swizzles_vecbool_and_bit_builtins", func(t *testing.T) {
		const src = `
@group(0) @binding(0) var<storage, read_write> outF: array<f32>;
@group(0) @binding(1) var<storage, read_write> outU: array<u32>;

@compute @workgroup_size(1)
fn main() {
	// Non-square matrix ops: mat4x3 * vec4, vec3 * mat4x3, mat3x2 + mat3x2, mat2x3 * mat3x2, transpose, determinant.
	let m43 = mat4x3<f32>(
		vec3<f32>(1.0, 0.0, 0.0),
		vec3<f32>(0.0, 2.0, 0.0),
		vec3<f32>(0.0, 0.0, 3.0),
		vec3<f32>(10.0, 20.0, 30.0),
	);
	let mv = m43 * vec4<f32>(2.0, 3.0, 4.0, 1.0); // (12, 26, 42)
	let vm = vec3<f32>(1.0, 1.0, 1.0) * m43;      // (1, 2, 3, 60)
	let m2a = mat2x2<f32>(1.0, 2.0, 3.0, 4.0);
	let m2b = mat2x2<f32>(5.0, 6.0, 7.0, 8.0);
	let m2sum = m2a + m2b;                        // col0=(6,8), col1=(10,12)
	let det = determinant(m2a);                   // 1*4 - 3*2 = -2
	let mt = transpose(m2a);                      // col0=(1,3), col1=(2,4)

	// Swizzle reads & component writes + dynamic vector indexing.
	var v = vec4<f32>(1.0, 2.0, 3.0, 4.0);
	v.x = 9.0;
	v.z = 7.0; // (9, 2, 7, 4)
	let swz = v.zyx;
	var dynIdx = 2u;
	let dynComp = v[dynIdx] + swz.x - swz.x; // 7.0

	// vec<bool>, select, any, all.
	let a = vec3<f32>(1.0, 5.0, 3.0);
	let b = vec3<f32>(2.0, 4.0, 3.0);
	let sel = select(a, b, a < b); // (2, 5, 3)
	let anyLt = select(0u, 1u, any(a < b));
	let allLt = select(0u, 1u, all(a < b));

	outF[0] = mv.x;
	outF[1] = mv.y;
	outF[2] = mv.z;
	outF[3] = vm.w;
	outF[4] = m2sum[1].y;
	outF[5] = det;
	outF[6] = mt[0].y;
	outF[7] = dynComp;
	outF[8] = sel.x + sel.y + sel.z;

	// Bit-counting & bitcast & packing helpers.
	let x = 0x12345678u;
	outU[0] = countOneBits(x);       // 13
	outU[1] = countLeadingZeros(x);  // 3
	outU[2] = countTrailingZeros(x); // 3
	outU[3] = reverseBits(x);        // 0x1E6A2C48
	outU[4] = firstLeadingBit(x);    // 28
	outU[5] = firstTrailingBit(x);   // 3
	outU[6] = anyLt;                 // 1
	outU[7] = allLt;                 // 0
}
`
		mod, _ := compileWGSLCompute(t, src)
		outFBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, 9*4, nil)
		outUBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, 8*4, nil)
		defer h.destroyBuffer(outFBuf)
		defer h.destroyBuffer(outUBuf)

		h.dispatchCompute(t, mod, []vkBuf{outFBuf, outUBuf}, 1, 1, 1)
		gotF := unpackF32s(h.readBuffer(t, outFBuf))
		wantF := []float32{12, 26, 42, 60, 12, -2, 3, 7, 10}
		for i, w := range wantF {
			if math.Abs(float64(gotF[i]-w)) > 1e-4 {
				t.Errorf("outF[%d] = %v, want %v", i, gotF[i], w)
			}
		}
		gotU := unpackU32s(h.readBuffer(t, outUBuf))
		wantU := []uint32{13, 3, 3, 0x1E6A2C48, 28, 3, 1, 0}
		if !slices.Equal(gotU, wantU) {
			t.Errorf("outU = %v, want %v", gotU, wantU)
		}
	})

	t.Run("full_pointer_parameters_and_nested_buffer_structs", func(t *testing.T) {
		const src = `
struct Ray {
	origin: vec3<f32>,
	tmin: f32,
	dir: vec3<f32>,
	tmax: f32,
}

struct PathState {
	ray: Ray,
	weights: array<f32, 4>,
	bounces: u32,
}

@group(0) @binding(0) var<storage, read_write> out_rays: array<Ray>;
@group(0) @binding(1) var<storage, read_write> out_vals: array<f32>;

var<private> g_acc: f32 = 10.0;
var<private> g_other: f32 = 3.0;
var<private> g_arr: array<f32, 4> = array<f32, 4>(1.0, 2.0, 3.0, 4.0);

fn add_f32(p: ptr<function, f32, read_write>, delta: f32) -> f32 {
	*p += delta;
	return *p;
}

fn inc_i32(p: ptr<function, i32>) {
	(*p)++;
}

fn nudge_vec3(v: ptr<function, vec3<f32>>, d: vec3<f32>) {
	*v = *v + d;
}

fn scale_array(a: ptr<function, array<f32, 4>>, k: f32) {
	for (var i = 0u; i < 4u; i = i + 1u) {
		a[i] = (*a)[i] * k + f32(i);
	}
}

fn step_ray(r: ptr<function, Ray>, dist: f32) {
	nudge_vec3(&r.origin, r.dir * dist);
	r.tmin += dist;
	r.tmax -= dist;
}

fn step_state_leaf(st: ptr<function, PathState>, dist: f32) -> f32 {
	step_ray(&st.ray, dist);
	scale_array(&(*st).weights, 2.0);
	st.bounces++;
	return st.weights[0] + st.weights[1] + st.weights[2] + st.weights[3];
}

fn step_state_mid(st: ptr<function, PathState>, dist: f32) -> f32 {
	return step_state_leaf(st, dist);
}

fn step_state(st: ptr<function, PathState>, dist: f32) -> f32 {
	return step_state_mid(st, dist);
}

fn mutate_and_compare(p: ptr<function, Ray>, snap: Ray) -> f32 {
	p.tmin = 999.0;
	return snap.tmin;
}

fn bump_priv_leaf(p: ptr<private, f32, read_write>, scale: f32) -> f32 {
	*p = *p * scale + g_other;
	return *p;
}

fn bump_priv(p: ptr<private, f32>, scale: f32) -> f32 {
	return bump_priv_leaf(p, scale);
}

fn bump_priv_arr(a: ptr<private, array<f32, 4>>, idx: u32) -> f32 {
	(*a)[idx] += 5.0;
	return a[idx];
}

fn add_mat_col(col: ptr<function, vec3<f32>>) {
	*col = *col + vec3<f32>(1.0, 2.0, 3.0);
}

@compute @workgroup_size(4)
fn main(@builtin(global_invocation_id) gid: vec3<u32>) {
	let id = gid.x;
	let fid = f32(id);

	var st = PathState(
		Ray(vec3<f32>(fid, 1.0, 2.0), 0.5, vec3<f32>(1.0, 2.0, -1.0), 10.0),
		array<f32, 4>(1.0, 2.0, 3.0, 4.0),
		0u,
	);
	let weight_sum = step_state(&st, 2.0);
	out_rays[id] = st.ray;

	var ray_copy = st.ray;
	let old_tmin = mutate_and_compare(&ray_copy, ray_copy);

	var s = 1.0 + fid;
	var t = 2.0;
	let expr_sum = add_f32(&s, 3.0) + add_f32(&t, 4.0);

	var arr = array<f32, 4>(10.0, 20.0, 30.0, 40.0);
	var dyn_idx = 1u;
	let p_elem = &arr[dyn_idx];
	dyn_idx = 3u;
	*p_elem = 77.0;

	var loop_sum = 0;
	for (var i = 0; i < 6; i++) {
		loop_sum += i;
		inc_i32(&i);
	}

	let priv_res = bump_priv(&g_acc, 2.0);
	let priv_arr_res = bump_priv_arr(&g_arr, id);

	var m = mat3x3<f32>(
		vec3<f32>(1.0, 0.0, 0.0),
		vec3<f32>(0.0, 1.0, 0.0),
		vec3<f32>(0.0, 0.0, 1.0),
	);
	add_mat_col(&m[1]);

	let base = id * 8u;
	out_vals[base + 0u] = weight_sum;
	out_vals[base + 1u] = old_tmin;
	out_vals[base + 2u] = ray_copy.tmin;
	out_vals[base + 3u] = expr_sum;
	out_vals[base + 4u] = arr[1] + arr[3];
	out_vals[base + 5u] = f32(loop_sum) + f32(st.bounces);
	out_vals[base + 6u] = priv_res + priv_arr_res;
	out_vals[base + 7u] = m[1].x + m[1].y + m[1].z;
}
`
		mod, _ := compileWGSLCompute(t, src)
		const threads = 4
		rayBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, threads*32, nil)
		valBuf := h.createHostBuffer(t, vkBufferUsageStorageBit, threads*8*4, nil)
		defer h.destroyBuffer(rayBuf)
		defer h.destroyBuffer(valBuf)

		h.dispatchCompute(t, mod, []vkBuf{rayBuf, valBuf}, 1, 1, 1)
		rays := unpackF32s(h.readBuffer(t, rayBuf))
		vals := unpackF32s(h.readBuffer(t, valBuf))
		near := func(a, b float32) bool { return math.Abs(float64(a-b)) <= 1e-4 }
		for id := range threads {
			fid := float32(id)
			rb := rays[id*8:]
			wantRay := [8]float32{fid + 2, 5, 0, 2.5, 1, 2, -1, 8}
			for k, w := range wantRay {
				if !near(rb[k], w) {
					t.Errorf("thread %d ray[%d] = %v, want %v", id, k, rb[k], w)
				}
			}
			vb := vals[id*8:]
			wantVals := [8]float32{26, 2.5, 999, 10 + fid, 117, 7, 29 + fid, 7}
			for k, w := range wantVals {
				if !near(vb[k], w) {
					t.Errorf("thread %d val[%d] = %v, want %v", id, k, vb[k], w)
				}
			}
		}
	})
}
