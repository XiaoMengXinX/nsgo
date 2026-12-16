// Package vkgpu implements a pure-Go (zero cgo, zero bundled DLLs) headless
// Vulkan 1.2 compute and VK_KHR_acceleration_structure / VK_KHR_ray_query
// backend shared by Windows, Linux, and Android.
package vkgpu

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"unsafe"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// vkFns holds the resolved Vulkan instance and device function pointers.
type vkFns struct {
	destroyInstance   uintptr
	destroyDevice     uintptr
	getDeviceQueue    uintptr
	deviceWaitIdle    uintptr
	queueWaitIdle     uintptr
	queueSubmit       uintptr
	createFence       uintptr
	destroyFence      uintptr
	waitForFences     uintptr
	resetFences       uintptr
	getFenceStatus    uintptr
	createCmdPool     uintptr
	destroyCmdPool    uintptr
	allocCmdBufs      uintptr
	freeCmdBufs       uintptr
	resetCmdBuf       uintptr
	beginCmdBuf       uintptr
	endCmdBuf         uintptr
	cmdPipelineBar    uintptr
	cmdBindPipeline   uintptr
	cmdBindDescSets   uintptr
	cmdDispatch       uintptr
	cmdDispatchInd    uintptr
	cmdCopyBuffer     uintptr
	cmdFillBuffer     uintptr
	cmdCopyBufToImg   uintptr
	cmdCopyImgToBuf   uintptr
	cmdCopyImage      uintptr
	createBuffer      uintptr
	destroyBuffer     uintptr
	getBufMemReq      uintptr
	allocMemory       uintptr
	freeMemory        uintptr
	bindBufferMem     uintptr
	mapMemory         uintptr
	unmapMemory       uintptr
	createImage       uintptr
	destroyImage      uintptr
	getImgMemReq      uintptr
	bindImageMem      uintptr
	createImageView   uintptr
	destroyImageView  uintptr
	createSampler     uintptr
	destroySampler    uintptr
	createShaderMod   uintptr
	destroyShaderMod  uintptr
	createPipeCache   uintptr
	destroyPipeCache  uintptr
	getPipeCacheData  uintptr
	createDescSetLay  uintptr
	destroyDescSetLay uintptr
	createPipeLayout  uintptr
	destroyPipeLayout uintptr
	createComputePipe uintptr
	destroyPipeline   uintptr
	createDescPool    uintptr
	destroyDescPool   uintptr
	allocDescSets     uintptr
	freeDescSets      uintptr
	updateDescSets    uintptr

	// Ray query / acceleration structure / buffer device address (optional).
	getBufDevAddr      uintptr
	createAccelKHR     uintptr
	destroyAccelKHR    uintptr
	getAccelBuildSizes uintptr
	getAccelDevAddr    uintptr
	cmdBuildAccelKHR   uintptr
}

// Headless is a pure-Go Vulkan headless compute and ray-query device
// implementing driver.GPUHeadless.
type Headless struct {
	mu     sync.Mutex
	closed bool

	instance    uintptr
	physDev     uintptr
	device      uintptr
	queue       uintptr
	queueFamily uint32
	fn          vkFns

	props             vkPhysicalDeviceProperties
	memProps          vkPhysicalDeviceMemoryProps
	accelProps        vkPhysicalDeviceAccelPropsKHR
	hasRayQuery       bool
	accelFloat2Format bool

	cmdPool  uint64
	cmdFree  []*cmdSlot
	inFlight []*cmdSlot

	stagingPool      []*stagingBuf
	stagingPoolBytes uint64

	descPools []uint64
	diskCache *diskPipelineCache

	buffers   map[driver.GPUID]*vkBuffer
	textures  map[driver.GPUID]*vkTexture
	samplers  map[driver.GPUID]uint64
	layouts   map[driver.GPUID]*vkBindGroupLayout
	groups    map[driver.GPUID]*vkBindGroup
	pipelines map[driver.GPUID]*vkComputePipeline
	accels    map[driver.GPUID]*vkAccel

	// Surface dimensions and CPU RGBA shadow for ReadSurface compatibility.
	width, height int
	surfaceRGBA   []byte

	// Pending deferred destructions attached to the next submission.
	pendingDestroy []func()

	ready *driver.GPUEvent
	emit  func(*driver.GPUEvent)
}

var _ driver.GPUHeadless = (*Headless)(nil)

// cmdSlot holds a reusable primary command buffer, its completion fence,
// and temporary staging/destruction resources tied to its execution.
type cmdSlot struct {
	cmd      uintptr
	fence    uint64
	staging  []*stagingBuf
	destroys []func()
}

// NewHeadless initializes a hardware Vulkan 1.2+ compute device (preferring a
// discrete GPU with VK_KHR_ray_query + VK_KHR_acceleration_structure) and
// skips CPU/software implementations such as lavapipe or SwiftShader.
func NewHeadless(cfg driver.GPUViewConfig, width, height int, emit func(*driver.GPUEvent)) (*Headless, error) {
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	getInstProc, err := loadVulkanLoader()
	if err != nil {
		return nil, err
	}

	globalProc := func(name string) uintptr {
		p := cstr(name)
		r := vkCall(getInstProc, 0, uintptr(unsafe.Pointer(p)))
		runtime.KeepAlive(p)
		return r
	}

	// Verify instance supports at least Vulkan 1.1 (prefer 1.2 for SPIR-V 1.4).
	instAPI := vkAPI12
	if enumVer := globalProc("vkEnumerateInstanceVersion"); enumVer != 0 {
		var ver uint32
		if int32(vkCall(enumVer, uintptr(unsafe.Pointer(&ver)))) == vkSuccess {
			if ver < vkAPI11 {
				return nil, fmt.Errorf("Vulkan instance version %d.%d is below 1.1", ver>>22, (ver>>12)&0x3ff)
			}
			if ver < vkAPI12 {
				instAPI = vkAPI11
			}
		}
	} else {
		return nil, errors.New("Vulkan 1.0 loader lacks Vulkan 1.1+/1.2 support")
	}

	createInst := globalProc("vkCreateInstance")
	if createInst == 0 {
		return nil, errors.New("vkCreateInstance missing")
	}

	appName := cstr("nsgo")
	appInfo := vkAppInfo{
		sType:            vkStructAppInfo,
		pApplicationName: appName,
		pEngineName:      appName,
		apiVersion:       instAPI,
	}
	instInfo := vkInstanceCreateInfo{
		sType:            vkStructInstanceCreateInfo,
		pApplicationInfo: uintptr(unsafe.Pointer(&appInfo)),
	}
	var inst uintptr
	r := int32(vkCall(createInst, uintptr(unsafe.Pointer(&instInfo)), 0, uintptr(unsafe.Pointer(&inst))))
	runtime.KeepAlive(appName)
	runtime.KeepAlive(&appInfo)
	runtime.KeepAlive(&instInfo)
	if r != vkSuccess || inst == 0 {
		return nil, fmt.Errorf("vkCreateInstance failed (VkResult %d)", r)
	}

	instProc := func(name string) uintptr {
		p := cstr(name)
		addr := vkCall(getInstProc, inst, uintptr(unsafe.Pointer(p)))
		runtime.KeepAlive(p)
		return addr
	}

	destroyInst := instProc("vkDestroyInstance")
	cleanupInst := func() {
		if destroyInst != 0 && inst != 0 {
			vkCall(destroyInst, inst, 0)
			inst = 0
		}
	}

	enumDevs := instProc("vkEnumeratePhysicalDevices")
	getProps := instProc("vkGetPhysicalDeviceProperties")
	getProps2 := instProc("vkGetPhysicalDeviceProperties2")
	getFeats2 := instProc("vkGetPhysicalDeviceFeatures2")
	getQueueProps := instProc("vkGetPhysicalDeviceQueueFamilyProperties")
	enumDevExts := instProc("vkEnumerateDeviceExtensionProperties")
	getMemProps := instProc("vkGetPhysicalDeviceMemoryProperties")
	getFormatProps := instProc("vkGetPhysicalDeviceFormatProperties")
	createDevice := instProc("vkCreateDevice")
	getDevProc := instProc("vkGetDeviceProcAddr")
	if enumDevs == 0 || getProps == 0 || getQueueProps == 0 || enumDevExts == 0 || getMemProps == 0 || createDevice == 0 || getDevProc == 0 {
		cleanupInst()
		return nil, errors.New("required Vulkan instance functions are missing")
	}

	var devCount uint32
	r = int32(vkCall(enumDevs, inst, uintptr(unsafe.Pointer(&devCount)), 0))
	if r != vkSuccess || devCount == 0 {
		cleanupInst()
		return nil, errors.New("no Vulkan physical devices available")
	}
	devs := make([]uintptr, devCount)
	r = int32(vkCall(enumDevs, inst, uintptr(unsafe.Pointer(&devCount)), uintptr(unsafe.Pointer(&devs[0]))))
	if r != vkSuccess && r != vkIncomplete {
		cleanupInst()
		return nil, fmt.Errorf("vkEnumeratePhysicalDevices failed (VkResult %d)", r)
	}
	devs = devs[:devCount]

	type candidate struct {
		pd          uintptr
		qf          uint32
		props       vkPhysicalDeviceProperties
		accelProps  vkPhysicalDeviceAccelPropsKHR
		hasRayQuery bool
		needsSPV14  bool
		score       int
	}
	var best *candidate

	for _, pd := range devs {
		var props vkPhysicalDeviceProperties
		vkCall(getProps, pd, uintptr(unsafe.Pointer(&props)))
		devName := cstrToGo(props.deviceName[:])
		if isSoftwareVulkanDevice(props.deviceType, devName) {
			continue
		}
		if props.apiVersion < vkAPI11 {
			continue
		}

		// Find a compute queue family (prefer one with graphics+compute+transfer, or any compute).
		var qCount uint32
		vkCall(getQueueProps, pd, uintptr(unsafe.Pointer(&qCount)), 0)
		if qCount == 0 {
			continue
		}
		qProps := make([]vkQueueFamilyProps, qCount)
		vkCall(getQueueProps, pd, uintptr(unsafe.Pointer(&qCount)), uintptr(unsafe.Pointer(&qProps[0])))
		qf := -1
		for i, qp := range qProps {
			if qp.queueCount > 0 && qp.queueFlags&vkQueueComputeBit != 0 {
				if qf < 0 || qp.queueFlags&vkQueueGraphicsBit != 0 {
					qf = i
					if qp.queueFlags&vkQueueGraphicsBit != 0 {
						break
					}
				}
			}
		}
		if qf < 0 {
			continue
		}

		// Enumerate device extensions.
		var eCount uint32
		vkCall(enumDevExts, pd, 0, uintptr(unsafe.Pointer(&eCount)), 0)
		exts := make([]vkExtProps, eCount)
		if eCount > 0 {
			vkCall(enumDevExts, pd, 0, uintptr(unsafe.Pointer(&eCount)), uintptr(unsafe.Pointer(&exts[0])))
		}
		extSet := make(map[string]bool, len(exts))
		for i := range exts {
			extSet[cstrToGo(exts[i].name[:])] = true
		}

		needsSPV14 := false
		if props.apiVersion < vkAPI12 {
			if !extSet["VK_KHR_spirv_1_4"] || !extSet["VK_KHR_shader_float_controls"] {
				continue
			}
			needsSPV14 = true
		}

		// Check VK_KHR_ray_query + VK_KHR_acceleration_structure + bufferDeviceAddress support.
		hasRQ := false
		var accelProps vkPhysicalDeviceAccelPropsKHR
		if props.apiVersion >= vkAPI12 &&
			extSet["VK_KHR_deferred_host_operations"] &&
			extSet["VK_KHR_acceleration_structure"] &&
			extSet["VK_KHR_ray_query"] &&
			getFeats2 != 0 && getProps2 != 0 {
			bda := vkBufferDeviceAddrFeats{sType: vkStructPhysicalDeviceBufferDeviceAddressFeats}
			as := vkAccelStructFeatsKHR{sType: vkStructPhysicalDeviceAccelFeaturesKHR, pNext: uintptr(unsafe.Pointer(&bda))}
			rq := vkRayQueryFeatsKHR{sType: vkStructPhysicalDeviceRayQueryFeaturesKHR, pNext: uintptr(unsafe.Pointer(&as))}
			f2 := vkPhysicalDeviceFeatures2{sType: vkStructPhysicalDeviceFeatures2, pNext: uintptr(unsafe.Pointer(&rq))}
			vkCall(getFeats2, pd, uintptr(unsafe.Pointer(&f2)))
			runtime.KeepAlive(&bda)
			runtime.KeepAlive(&as)
			runtime.KeepAlive(&rq)
			runtime.KeepAlive(&f2)
			if bda.bda != 0 && as.accelStruct != 0 && rq.rayQuery != 0 {
				hasRQ = true
				accelProps = vkPhysicalDeviceAccelPropsKHR{sType: vkStructPhysicalDeviceAccelPropertiesKHR}
				p2 := vkPhysicalDeviceProperties2{sType: vkStructPhysicalDeviceProperties2, pNext: uintptr(unsafe.Pointer(&accelProps))}
				vkCall(getProps2, pd, uintptr(unsafe.Pointer(&p2)))
				runtime.KeepAlive(&p2)
			}
		}

		score := 0
		if hasRQ {
			score += 1000
		}
		switch props.deviceType {
		case vkPhysDevDiscreteGPU:
			score += 200
		case vkPhysDevIntegratedGPU:
			score += 100
		case vkPhysDevVirtualGPU:
			score += 20
		default:
			score += 10
		}
		if props.apiVersion >= vkAPI12 {
			score += 5
		}

		if best == nil || score > best.score {
			c := candidate{
				pd:          pd,
				qf:          uint32(qf),
				props:       props,
				accelProps:  accelProps,
				hasRayQuery: hasRQ,
				needsSPV14:  needsSPV14,
				score:       score,
			}
			best = &c
		}
	}

	if best == nil {
		cleanupInst()
		return nil, errors.New("no hardware Vulkan compute device available")
	}

	var memProps vkPhysicalDeviceMemoryProps
	vkCall(getMemProps, best.pd, uintptr(unsafe.Pointer(&memProps)))

	accelFloat2 := false
	if best.hasRayQuery && getFormatProps != 0 {
		var fp vkFormatProperties
		vkCall(getFormatProps, best.pd, vkFormatR32G32Sfloat, uintptr(unsafe.Pointer(&fp)))
		accelFloat2 = fp.bufferFeatures&vkFormatFeatureAccelVertexBufferBitKHR != 0
	}

	// Create logical device.
	prio := float32(1.0)
	qci := vkDeviceQueueCreateInfo{
		sType:            vkStructDeviceQueueCreateInfo,
		queueFamilyIndex: best.qf,
		queueCount:       1,
		pQueuePriorities: &prio,
	}

	var pNext uintptr
	var extNames []*byte
	var bdaFeats vkBufferDeviceAddrFeats
	var asFeats vkAccelStructFeatsKHR
	var rqFeats vkRayQueryFeatsKHR
	if best.needsSPV14 {
		extNames = append(extNames, cstr("VK_KHR_shader_float_controls"), cstr("VK_KHR_spirv_1_4"))
	}
	if best.hasRayQuery {
		bdaFeats = vkBufferDeviceAddrFeats{
			sType: vkStructPhysicalDeviceBufferDeviceAddressFeats,
			bda:   1,
		}
		asFeats = vkAccelStructFeatsKHR{
			sType:       vkStructPhysicalDeviceAccelFeaturesKHR,
			pNext:       uintptr(unsafe.Pointer(&bdaFeats)),
			accelStruct: 1,
		}
		rqFeats = vkRayQueryFeatsKHR{
			sType:    vkStructPhysicalDeviceRayQueryFeaturesKHR,
			pNext:    uintptr(unsafe.Pointer(&asFeats)),
			rayQuery: 1,
		}
		pNext = uintptr(unsafe.Pointer(&rqFeats))
		extNames = append(extNames,
			cstr("VK_KHR_deferred_host_operations"),
			cstr("VK_KHR_acceleration_structure"),
			cstr("VK_KHR_ray_query"),
		)
	}

	dci := vkDeviceCreateInfo{
		sType:                vkStructDeviceCreateInfo,
		pNext:                pNext,
		queueCreateInfoCount: 1,
		pQueueCreateInfos:    uintptr(unsafe.Pointer(&qci)),
	}
	if len(extNames) > 0 {
		dci.enabledExtensionCount = uint32(len(extNames))
		dci.ppEnabledExtensionNames = uintptr(unsafe.Pointer(&extNames[0]))
	}
	var dev uintptr
	r = int32(vkCall(createDevice, best.pd, uintptr(unsafe.Pointer(&dci)), 0, uintptr(unsafe.Pointer(&dev))))
	runtime.KeepAlive(&prio)
	runtime.KeepAlive(&qci)
	runtime.KeepAlive(&bdaFeats)
	runtime.KeepAlive(&asFeats)
	runtime.KeepAlive(&rqFeats)
	runtime.KeepAlive(extNames)
	runtime.KeepAlive(&dci)
	if r != vkSuccess || dev == 0 {
		cleanupInst()
		return nil, fmt.Errorf("vkCreateDevice failed (VkResult %d)", r)
	}

	devProc := func(name string) uintptr {
		p := cstr(name)
		addr := vkCall(getDevProc, dev, uintptr(unsafe.Pointer(p)))
		runtime.KeepAlive(p)
		return addr
	}

	h := &Headless{
		instance:          inst,
		physDev:           best.pd,
		device:            dev,
		queueFamily:       best.qf,
		props:             best.props,
		memProps:          memProps,
		accelProps:        best.accelProps,
		hasRayQuery:       best.hasRayQuery,
		accelFloat2Format: accelFloat2,
		width:             width,
		height:            height,
		surfaceRGBA:       make([]byte, width*height*4),
		buffers:           map[driver.GPUID]*vkBuffer{},
		textures:          map[driver.GPUID]*vkTexture{},
		samplers:          map[driver.GPUID]uint64{},
		layouts:           map[driver.GPUID]*vkBindGroupLayout{},
		groups:            map[driver.GPUID]*vkBindGroup{},
		pipelines:         map[driver.GPUID]*vkComputePipeline{},
		accels:            map[driver.GPUID]*vkAccel{},
		emit:              emit,
	}

	h.fn = vkFns{
		destroyInstance:   destroyInst,
		destroyDevice:     devProc("vkDestroyDevice"),
		getDeviceQueue:    devProc("vkGetDeviceQueue"),
		deviceWaitIdle:    devProc("vkDeviceWaitIdle"),
		queueWaitIdle:     devProc("vkQueueWaitIdle"),
		queueSubmit:       devProc("vkQueueSubmit"),
		createFence:       devProc("vkCreateFence"),
		destroyFence:      devProc("vkDestroyFence"),
		waitForFences:     devProc("vkWaitForFences"),
		resetFences:       devProc("vkResetFences"),
		getFenceStatus:    devProc("vkGetFenceStatus"),
		createCmdPool:     devProc("vkCreateCommandPool"),
		destroyCmdPool:    devProc("vkDestroyCommandPool"),
		allocCmdBufs:      devProc("vkAllocateCommandBuffers"),
		freeCmdBufs:       devProc("vkFreeCommandBuffers"),
		resetCmdBuf:       devProc("vkResetCommandBuffer"),
		beginCmdBuf:       devProc("vkBeginCommandBuffer"),
		endCmdBuf:         devProc("vkEndCommandBuffer"),
		cmdPipelineBar:    devProc("vkCmdPipelineBarrier"),
		cmdBindPipeline:   devProc("vkCmdBindPipeline"),
		cmdBindDescSets:   devProc("vkCmdBindDescriptorSets"),
		cmdDispatch:       devProc("vkCmdDispatch"),
		cmdDispatchInd:    devProc("vkCmdDispatchIndirect"),
		cmdCopyBuffer:     devProc("vkCmdCopyBuffer"),
		cmdFillBuffer:     devProc("vkCmdFillBuffer"),
		cmdCopyBufToImg:   devProc("vkCmdCopyBufferToImage"),
		cmdCopyImgToBuf:   devProc("vkCmdCopyImageToBuffer"),
		cmdCopyImage:      devProc("vkCmdCopyImage"),
		createBuffer:      devProc("vkCreateBuffer"),
		destroyBuffer:     devProc("vkDestroyBuffer"),
		getBufMemReq:      devProc("vkGetBufferMemoryRequirements"),
		allocMemory:       devProc("vkAllocateMemory"),
		freeMemory:        devProc("vkFreeMemory"),
		bindBufferMem:     devProc("vkBindBufferMemory"),
		mapMemory:         devProc("vkMapMemory"),
		unmapMemory:       devProc("vkUnmapMemory"),
		createImage:       devProc("vkCreateImage"),
		destroyImage:      devProc("vkDestroyImage"),
		getImgMemReq:      devProc("vkGetImageMemoryRequirements"),
		bindImageMem:      devProc("vkBindImageMemory"),
		createImageView:   devProc("vkCreateImageView"),
		destroyImageView:  devProc("vkDestroyImageView"),
		createSampler:     devProc("vkCreateSampler"),
		destroySampler:    devProc("vkDestroySampler"),
		createShaderMod:   devProc("vkCreateShaderModule"),
		destroyShaderMod:  devProc("vkDestroyShaderModule"),
		createPipeCache:   devProc("vkCreatePipelineCache"),
		destroyPipeCache:  devProc("vkDestroyPipelineCache"),
		getPipeCacheData:  devProc("vkGetPipelineCacheData"),
		createDescSetLay:  devProc("vkCreateDescriptorSetLayout"),
		destroyDescSetLay: devProc("vkDestroyDescriptorSetLayout"),
		createPipeLayout:  devProc("vkCreatePipelineLayout"),
		destroyPipeLayout: devProc("vkDestroyPipelineLayout"),
		createComputePipe: devProc("vkCreateComputePipelines"),
		destroyPipeline:   devProc("vkDestroyPipeline"),
		createDescPool:    devProc("vkCreateDescriptorPool"),
		destroyDescPool:   devProc("vkDestroyDescriptorPool"),
		allocDescSets:     devProc("vkAllocateDescriptorSets"),
		freeDescSets:      devProc("vkFreeDescriptorSets"),
		updateDescSets:    devProc("vkUpdateDescriptorSets"),
	}

	required := []uintptr{
		h.fn.destroyDevice, h.fn.getDeviceQueue, h.fn.deviceWaitIdle, h.fn.queueWaitIdle,
		h.fn.queueSubmit, h.fn.createFence, h.fn.destroyFence, h.fn.waitForFences,
		h.fn.resetFences, h.fn.getFenceStatus, h.fn.createCmdPool, h.fn.destroyCmdPool,
		h.fn.allocCmdBufs, h.fn.freeCmdBufs, h.fn.resetCmdBuf, h.fn.beginCmdBuf,
		h.fn.endCmdBuf, h.fn.cmdPipelineBar, h.fn.cmdBindPipeline, h.fn.cmdBindDescSets,
		h.fn.cmdDispatch, h.fn.cmdDispatchInd, h.fn.cmdCopyBuffer, h.fn.cmdFillBuffer,
		h.fn.cmdCopyBufToImg, h.fn.cmdCopyImgToBuf, h.fn.cmdCopyImage,
		h.fn.createBuffer, h.fn.destroyBuffer, h.fn.getBufMemReq, h.fn.allocMemory,
		h.fn.freeMemory, h.fn.bindBufferMem, h.fn.mapMemory, h.fn.unmapMemory,
		h.fn.createImage, h.fn.destroyImage, h.fn.getImgMemReq, h.fn.bindImageMem,
		h.fn.createImageView, h.fn.destroyImageView, h.fn.createSampler, h.fn.destroySampler,
		h.fn.createShaderMod, h.fn.destroyShaderMod, h.fn.createPipeCache, h.fn.destroyPipeCache,
		h.fn.getPipeCacheData, h.fn.createDescSetLay, h.fn.destroyDescSetLay,
		h.fn.createPipeLayout, h.fn.destroyPipeLayout, h.fn.createComputePipe, h.fn.destroyPipeline,
		h.fn.createDescPool, h.fn.destroyDescPool, h.fn.allocDescSets, h.fn.freeDescSets,
		h.fn.updateDescSets,
	}
	if slices.Contains(required, 0) {
		h.Release()
		return nil, errors.New("required Vulkan device functions are missing")
	}

	if h.hasRayQuery {
		h.fn.getBufDevAddr = devProc("vkGetBufferDeviceAddress")
		if h.fn.getBufDevAddr == 0 {
			h.fn.getBufDevAddr = devProc("vkGetBufferDeviceAddressKHR")
		}
		h.fn.createAccelKHR = devProc("vkCreateAccelerationStructureKHR")
		h.fn.destroyAccelKHR = devProc("vkDestroyAccelerationStructureKHR")
		h.fn.getAccelBuildSizes = devProc("vkGetAccelerationStructureBuildSizesKHR")
		h.fn.getAccelDevAddr = devProc("vkGetAccelerationStructureDeviceAddressKHR")
		h.fn.cmdBuildAccelKHR = devProc("vkCmdBuildAccelerationStructuresKHR")
		if h.fn.getBufDevAddr == 0 || h.fn.createAccelKHR == 0 || h.fn.destroyAccelKHR == 0 ||
			h.fn.getAccelBuildSizes == 0 || h.fn.getAccelDevAddr == 0 || h.fn.cmdBuildAccelKHR == 0 {
			h.hasRayQuery = false
		}
	}

	vkCall(h.fn.getDeviceQueue, h.device, uintptr(h.queueFamily), 0, uintptr(unsafe.Pointer(&h.queue)))
	if h.queue == 0 {
		h.Release()
		return nil, errors.New("vkGetDeviceQueue returned null queue")
	}

	cpInfo := vkCommandPoolCreateInfo{
		sType:            vkStructCommandPoolCreateInfo,
		flags:            vkCmdPoolCreateResetCmdBufBit,
		queueFamilyIndex: h.queueFamily,
	}
	r = int32(vkCall(h.fn.createCmdPool, h.device, uintptr(unsafe.Pointer(&cpInfo)), 0, uintptr(unsafe.Pointer(&h.cmdPool))))
	runtime.KeepAlive(&cpInfo)
	if r != vkSuccess || h.cmdPool == 0 {
		h.Release()
		return nil, fmt.Errorf("vkCreateCommandPool failed (VkResult %d)", r)
	}

	h.diskCache = newDefaultDiskPipelineCache(
		h.props.vendorID, h.props.deviceID, h.props.driverVersion, h.props.pipelineCacheUUID,
	)

	h.ready = h.buildReadyEvent(cfg)
	return h, nil
}

func (h *Headless) buildReadyEvent(cfg driver.GPUViewConfig) *driver.GPUEvent {
	lim := driver.DefaultGPULimits()
	vl := h.props.limits
	if vl.maxImageDimension2D > 0 {
		lim.MaxTextureDimension2D = vl.maxImageDimension2D
	}
	if vl.maxImageDimension3D > 0 {
		lim.MaxTextureDimension3D = vl.maxImageDimension3D
	}
	if vl.maxImageArrayLayers > 0 {
		lim.MaxTextureArrayLayers = vl.maxImageArrayLayers
	}
	if vl.maxUniformBufferRange > 0 {
		lim.MaxUniformBufferSize = uint64(vl.maxUniformBufferRange)
	}
	if vl.maxStorageBufferRange > 0 {
		lim.MaxStorageBufferBindingSize = uint64(vl.maxStorageBufferRange)
	}
	// Report generous MaxBufferSize bounded by available device-local heap memory (at least 256 MiB, capped at 2 GiB).
	var maxDevHeap uint64
	for i := uint32(0); i < h.memProps.memoryHeapCount; i++ {
		if h.memProps.memoryHeaps[i].flags&vkMemDeviceLocalBit != 0 {
			if h.memProps.memoryHeaps[i].size > maxDevHeap {
				maxDevHeap = h.memProps.memoryHeaps[i].size
			}
		}
	}
	if maxDevHeap > lim.MaxBufferSize {
		lim.MaxBufferSize = min(maxDevHeap, 2<<30)
	}
	if lim.MaxStorageBufferBindingSize > lim.MaxBufferSize {
		lim.MaxBufferSize = lim.MaxStorageBufferBindingSize
	}
	if vl.maxBoundDescriptorSets > 0 {
		lim.MaxBindGroups = min(vl.maxBoundDescriptorSets, 4)
	}
	if vl.minUniformBufferOffsetAlignment > 0 {
		lim.MinUniformBufferAlignment = uint32(max(vl.minUniformBufferOffsetAlignment, 16))
	}
	if vl.maxComputeWorkGroupSize[0] > 0 {
		lim.MaxComputeWorkgroupSizeX = vl.maxComputeWorkGroupSize[0]
		lim.MaxComputeWorkgroupSizeY = vl.maxComputeWorkGroupSize[1]
		lim.MaxComputeWorkgroupSizeZ = vl.maxComputeWorkGroupSize[2]
	}
	if vl.maxComputeWorkGroupInvocations > 0 {
		lim.MaxComputeInvocationsPerGroup = vl.maxComputeWorkGroupInvocations
	}
	if vl.maxComputeWorkGroupCount[0] > 0 {
		m := min(vl.maxComputeWorkGroupCount[0], min(vl.maxComputeWorkGroupCount[1], vl.maxComputeWorkGroupCount[2]))
		if m > 0 {
			lim.MaxComputeWorkgroupsPerDim = m
		}
	}

	if h.hasRayQuery {
		clampU32 := func(v uint64, fallback uint32) uint32 {
			if v == 0 {
				return fallback
			}
			if v > uint64(^uint32(0)) {
				return ^uint32(0)
			}
			return uint32(v)
		}
		lim.MaxBLASGeometries = clampU32(h.accelProps.maxGeometryCount, 65536)
		lim.MaxBLASTriangles = clampU32(h.accelProps.maxPrimitiveCount, 1<<24)
		lim.MaxTLASInstances = clampU32(h.accelProps.maxInstanceCount, 1<<20)
	}

	feat := driver.GPUFeatures{
		StorageBuffers:   true,
		StorageTextures:  true,
		Compute:          true,
		ExtendedFormats:  true,
		Texture3D:        true,
		RayQuery:         h.hasRayQuery,
		RayQueryHardware: h.hasRayQuery,
	}

	return &driver.GPUEvent{
		Kind:              driver.GPUEventDeviceReady,
		Generation:        1,
		Width:             h.width,
		Height:            h.height,
		SurfaceFormat:     driver.GPUFormatRGBA8Unorm,
		SurfaceColorSpace: driver.GPUColorSpaceSRGB,
		FramesInFlight:    driver.NormalizeFramesInFlight(cfg.FramesInFlight),
		Limits:            lim,
		Features:          feat,
		Adapter: driver.GPUAdapterInfo{
			API:         driver.GPUAPIVulkan,
			Vendor:      vkVendorName(h.props.vendorID),
			Description: cstrToGo(h.props.deviceName[:]),
		},
	}
}

// Ready returns the device's GPUEventDeviceReady.
func (h *Headless) Ready() *driver.GPUEvent { return h.ready }

func (h *Headless) fail(code driver.GPUErrorCode, format string, args ...any) {
	if h.emit != nil {
		h.emit(&driver.GPUEvent{
			Kind:       driver.GPUEventError,
			Generation: 1,
			ErrorCode:  code,
			Message:    fmt.Sprintf(format, args...),
		})
	}
}

func (h *Headless) acquireCmdSlot() (*cmdSlot, error) {
	h.reclaimCompletedLocked()
	if n := len(h.cmdFree); n > 0 {
		s := h.cmdFree[n-1]
		h.cmdFree = h.cmdFree[:n-1]
		r := int32(vkCall(h.fn.resetCmdBuf, s.cmd, 0))
		if r != vkSuccess {
			return nil, fmt.Errorf("vkResetCommandBuffer failed (VkResult %d)", r)
		}
		r = int32(vkCall(h.fn.resetFences, h.device, 1, uintptr(unsafe.Pointer(&s.fence))))
		if r != vkSuccess {
			return nil, fmt.Errorf("vkResetFences failed (VkResult %d)", r)
		}
		return s, nil
	}

	ai := vkCommandBufferAllocateInfo{
		sType:              vkStructCommandBufferAllocateInfo,
		commandPool:        h.cmdPool,
		level:              vkCmdBufLevelPrimary,
		commandBufferCount: 1,
	}
	var cmd uintptr
	r := int32(vkCall(h.fn.allocCmdBufs, h.device, uintptr(unsafe.Pointer(&ai)), uintptr(unsafe.Pointer(&cmd))))
	runtime.KeepAlive(&ai)
	if r != vkSuccess || cmd == 0 {
		return nil, fmt.Errorf("vkAllocateCommandBuffers failed (VkResult %d)", r)
	}
	fci := vkFenceCreateInfo{sType: vkStructFenceCreateInfo}
	var fence uint64
	r = int32(vkCall(h.fn.createFence, h.device, uintptr(unsafe.Pointer(&fci)), 0, uintptr(unsafe.Pointer(&fence))))
	runtime.KeepAlive(&fci)
	if r != vkSuccess || fence == 0 {
		vkCall(h.fn.freeCmdBufs, h.device, uintptr(h.cmdPool), 1, uintptr(unsafe.Pointer(&cmd)))
		return nil, fmt.Errorf("vkCreateFence failed (VkResult %d)", r)
	}
	return &cmdSlot{cmd: cmd, fence: fence}, nil
}

func (h *Headless) reclaimCompletedLocked() {
	keep := h.inFlight[:0]
	for _, s := range h.inFlight {
		r := int32(vkCall(h.fn.getFenceStatus, h.device, uintptr(s.fence)))
		if r == vkSuccess {
			h.cleanupSlotLocked(s)
			h.cmdFree = append(h.cmdFree, s)
		} else {
			keep = append(keep, s)
		}
	}
	h.inFlight = keep
}

func (h *Headless) waitSlotLocked(s *cmdSlot) error {
	r := int32(vkCall(h.fn.waitForFences, h.device, 1, uintptr(unsafe.Pointer(&s.fence)), 1, ^uintptr(0)))
	if r != vkSuccess {
		return fmt.Errorf("vkWaitForFences failed (VkResult %d)", r)
	}
	return nil
}

func (h *Headless) waitAllLocked() {
	if len(h.inFlight) > 0 {
		fences := make([]uint64, len(h.inFlight))
		for i, s := range h.inFlight {
			fences[i] = s.fence
		}
		vkCall(h.fn.waitForFences, h.device, uintptr(len(fences)), uintptr(unsafe.Pointer(&fences[0])), 1, ^uintptr(0))
		runtime.KeepAlive(fences)
		for _, s := range h.inFlight {
			h.cleanupSlotLocked(s)
			h.cmdFree = append(h.cmdFree, s)
		}
		h.inFlight = h.inFlight[:0]
	} else if h.queue != 0 {
		vkCall(h.fn.queueWaitIdle, h.queue)
	}
	for _, fn := range h.pendingDestroy {
		fn()
	}
	h.pendingDestroy = nil
}

func (h *Headless) cleanupSlotLocked(s *cmdSlot) {
	for _, st := range s.staging {
		h.recycleStagingBuf(st)
	}
	s.staging = nil
	for _, fn := range s.destroys {
		fn()
	}
	s.destroys = nil
}

// Wait blocks until the GPU has finished every frame submitted before it.
func (h *Headless) Wait() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.waitAllLocked()
}

// Release waits for all submitted work and frees all Vulkan objects.
func (h *Headless) Release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	if h.device != 0 {
		if h.fn.deviceWaitIdle != 0 {
			vkCall(h.fn.deviceWaitIdle, h.device)
		}
		for _, s := range h.inFlight {
			h.cleanupSlotLocked(s)
			if s.fence != 0 && h.fn.destroyFence != 0 {
				vkCall(h.fn.destroyFence, h.device, uintptr(s.fence), 0)
			}
		}
		h.inFlight = nil
		for _, s := range h.cmdFree {
			h.cleanupSlotLocked(s)
			if s.fence != 0 && h.fn.destroyFence != 0 {
				vkCall(h.fn.destroyFence, h.device, uintptr(s.fence), 0)
			}
		}
		h.cmdFree = nil
		for _, st := range h.stagingPool {
			h.destroyStagingBuf(st)
		}
		h.stagingPool = nil
		h.stagingPoolBytes = 0
		for _, fn := range h.pendingDestroy {
			fn()
		}
		h.pendingDestroy = nil

		for _, p := range h.pipelines {
			h.destroyComputePipelineImmediate(p)
		}
		h.pipelines = nil
		for _, g := range h.groups {
			h.destroyBindGroupImmediate(g)
		}
		h.groups = nil
		for _, l := range h.layouts {
			if l.handle != 0 && h.fn.destroyDescSetLay != 0 {
				vkCall(h.fn.destroyDescSetLay, h.device, uintptr(l.handle), 0)
			}
		}
		h.layouts = nil
		for _, pool := range h.descPools {
			if pool != 0 && h.fn.destroyDescPool != 0 {
				vkCall(h.fn.destroyDescPool, h.device, uintptr(pool), 0)
			}
		}
		h.descPools = nil
		for _, a := range h.accels {
			h.destroyAccelImmediate(a)
		}
		h.accels = nil
		for _, b := range h.buffers {
			h.destroyBufferImmediate(b)
		}
		h.buffers = nil
		for _, t := range h.textures {
			h.destroyTextureImmediate(t)
		}
		h.textures = nil
		for _, s := range h.samplers {
			if s != 0 && h.fn.destroySampler != 0 {
				vkCall(h.fn.destroySampler, h.device, uintptr(s), 0)
			}
		}
		h.samplers = nil

		if h.cmdPool != 0 && h.fn.destroyCmdPool != 0 {
			vkCall(h.fn.destroyCmdPool, h.device, uintptr(h.cmdPool), 0)
			h.cmdPool = 0
		}
		if h.fn.destroyDevice != 0 {
			vkCall(h.fn.destroyDevice, h.device, 0)
		}
		h.device = 0
	}
	if h.instance != 0 {
		if h.fn.destroyInstance != 0 {
			vkCall(h.fn.destroyInstance, h.instance, 0)
		}
		h.instance = 0
	}
}
