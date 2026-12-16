package vkgpu

import (
	"slices"
	"strings"
)

// Vulkan 1.2 + VK_KHR_acceleration_structure + VK_KHR_ray_query ABI constants
// and 64-bit C struct definitions (zero cgo).

const (
	vkSuccess    int32 = 0
	vkNotReady   int32 = 1
	vkTimeout    int32 = 2
	vkIncomplete int32 = 5

	vkErrorOutOfHostMemory   int32 = -1
	vkErrorOutOfDeviceMemory int32 = -2
	vkErrorDeviceLost        int32 = -4
	vkErrorOutOfPoolMemory   int32 = -1000069000
	vkErrorFragmentedPool    int32 = -12

	vkAPI11 uint32 = (1 << 22) | (1 << 12)
	vkAPI12 uint32 = (1 << 22) | (2 << 12)

	// VkStructureType values.
	vkStructAppInfo                                = 0
	vkStructInstanceCreateInfo                     = 1
	vkStructDeviceQueueCreateInfo                  = 2
	vkStructDeviceCreateInfo                       = 3
	vkStructSubmitInfo                             = 4
	vkStructMemoryAllocateInfo                     = 5
	vkStructFenceCreateInfo                        = 8
	vkStructBufferCreateInfo                       = 12
	vkStructImageCreateInfo                        = 14
	vkStructImageViewCreateInfo                    = 15
	vkStructShaderModuleCreateInfo                 = 16
	vkStructPipelineCacheCreateInfo                = 17
	vkStructPipelineShaderStageCreateInfo          = 18
	vkStructComputePipelineCreateInfo              = 29
	vkStructPipelineLayoutCreateInfo               = 30
	vkStructSamplerCreateInfo                      = 31
	vkStructDescriptorSetLayoutCreateInfo          = 32
	vkStructDescriptorPoolCreateInfo               = 33
	vkStructDescriptorSetAllocateInfo              = 34
	vkStructWriteDescriptorSet                     = 35
	vkStructCommandPoolCreateInfo                  = 39
	vkStructCommandBufferAllocateInfo              = 40
	vkStructCommandBufferBeginInfo                 = 42
	vkStructImageMemoryBarrier                     = 45
	vkStructMemoryBarrier                          = 46
	vkStructPhysicalDeviceFeatures2                = 1000059000
	vkStructPhysicalDeviceProperties2              = 1000059001
	vkStructMemoryAllocateFlagsInfo                = 1000060000
	vkStructAccelBuildGeometryInfoKHR              = 1000150000
	vkStructAccelDeviceAddressInfoKHR              = 1000150002
	vkStructAccelGeometryInstancesDataKHR          = 1000150004
	vkStructAccelGeometryTrianglesDataKHR          = 1000150005
	vkStructAccelGeometryKHR                       = 1000150006
	vkStructWriteDescriptorSetAccelKHR             = 1000150007
	vkStructPhysicalDeviceAccelFeaturesKHR         = 1000150013
	vkStructPhysicalDeviceAccelPropertiesKHR       = 1000150014
	vkStructAccelCreateInfoKHR                     = 1000150017
	vkStructAccelBuildSizesInfoKHR                 = 1000150020
	vkStructBufferDeviceAddressInfo                = 1000244001
	vkStructPhysicalDeviceBufferDeviceAddressFeats = 1000257000
	vkStructPhysicalDeviceRayQueryFeaturesKHR      = 1000348013

	// VkPhysicalDeviceType values.
	vkPhysDevOther         = 0
	vkPhysDevIntegratedGPU = 1
	vkPhysDevDiscreteGPU   = 2
	vkPhysDevVirtualGPU    = 3
	vkPhysDevCPU           = 4

	// Queue flags.
	vkQueueGraphicsBit = 0x00000001
	vkQueueComputeBit  = 0x00000002
	vkQueueTransferBit = 0x00000004

	// Command pool / buffer flags.
	vkCmdPoolCreateResetCmdBufBit = 0x00000002
	vkCmdBufLevelPrimary          = 0
	vkCmdBufOneTimeSubmitBit      = 0x00000001

	// Descriptor types.
	vkDescTypeSampler                  = 0
	vkDescTypeSampledImage             = 2
	vkDescTypeStorageImage             = 3
	vkDescTypeUniformBuffer            = 6
	vkDescTypeStorageBuffer            = 7
	vkDescTypeUniformBufferDynamic     = 8
	vkDescTypeStorageBufferDynamic     = 9
	vkDescTypeAccelerationStructureKHR = 1000150000

	vkDescPoolCreateFreeDescriptorSetBit = 0x00000001

	// Shader stages & pipeline bind points.
	vkShaderStageComputeBit = 0x00000020
	vkPipelineBindCompute   = 1

	// Buffer usage bits.
	vkBufUsageTransferSrcBit                         = 0x00000001
	vkBufUsageTransferDstBit                         = 0x00000002
	vkBufUsageUniformBufferBit                       = 0x00000010
	vkBufUsageStorageBufferBit                       = 0x00000020
	vkBufUsageIndexBufferBit                         = 0x00000040
	vkBufUsageVertexBufferBit                        = 0x00000080
	vkBufUsageIndirectBufferBit                      = 0x00000100
	vkBufUsageShaderDeviceAddressBit                 = 0x00020000
	vkBufUsageAccelBuildInputReadOnlyBitKHR          = 0x00080000
	vkBufUsageAccelerationStructureStorageKHR        = 0x00100000
	vkMemoryAllocateDeviceAddressBit                 = 0x00000002
	vkSharingModeExclusive                           = 0
	vkWholeSize                               uint64 = ^uint64(0)

	// Memory property flags.
	vkMemDeviceLocalBit  = 0x00000001
	vkMemHostVisibleBit  = 0x00000002
	vkMemHostCoherentBit = 0x00000004
	vkMemHostCachedBit   = 0x00000008

	// Pipeline stage flags.
	vkStageTopOfPipeBit                  = 0x00000001
	vkStageDrawIndirectBit               = 0x00000002
	vkStageComputeShaderBit              = 0x00000800
	vkStageTransferBit                   = 0x00001000
	vkStageBottomOfPipeBit               = 0x00002000
	vkStageHostBit                       = 0x00004000
	vkStageAllCommandsBit                = 0x00010000
	vkStageAccelerationStructureBuildKHR = 0x02000000

	// Access flags.
	vkAccessIndirectCommandReadBit        = 0x00000001
	vkAccessUniformReadBit                = 0x00000008
	vkAccessShaderReadBit                 = 0x00000020
	vkAccessShaderWriteBit                = 0x00000040
	vkAccessTransferReadBit               = 0x00000800
	vkAccessTransferWriteBit              = 0x00001000
	vkAccessHostReadBit                   = 0x00002000
	vkAccessHostWriteBit                  = 0x00004000
	vkAccessMemoryReadBit                 = 0x00008000
	vkAccessMemoryWriteBit                = 0x00010000
	vkAccessAccelerationStructureReadKHR  = 0x00200000
	vkAccessAccelerationStructureWriteKHR = 0x00400000

	// Acceleration structure constants.
	vkAccelTypeTopLevelKHR    = 0
	vkAccelTypeBottomLevelKHR = 1

	vkAccelBuildTypeDeviceKHR = 1

	vkAccelBuildModeBuildKHR  = 0
	vkAccelBuildModeUpdateKHR = 1

	vkAccelBuildFlagAllowUpdateKHR     = 0x00000001
	vkAccelBuildFlagPreferFastTraceKHR = 0x00000004
	vkAccelBuildFlagPreferFastBuildKHR = 0x00000008

	vkGeometryTypeTrianglesKHR = 0
	vkGeometryTypeInstancesKHR = 2

	vkGeometryFlagOpaqueKHR                  = 0x00000001
	vkGeometryFlagNoDuplicateAnyHitInvokeKHR = 0x00000002

	vkIndexTypeUint16  = 0
	vkIndexTypeUint32  = 1
	vkIndexTypeNoneKHR = 1000165000

	// Formats.
	vkFormatUndefined              = 0
	vkFormatR8Unorm                = 9
	vkFormatR8G8Unorm              = 16
	vkFormatR8G8B8A8Unorm          = 37
	vkFormatR8G8B8A8Srgb           = 43
	vkFormatB8G8R8A8Unorm          = 44
	vkFormatB8G8R8A8Srgb           = 50
	vkFormatA2B10G10R10UnormPack32 = 64
	vkFormatR32G32Sfloat           = 103
	vkFormatR32G32B32Sfloat        = 106
	vkFormatR32G32B32A32Sfloat     = 109
	vkFormatR32Sfloat              = 100
	vkFormatR16G16B16A16Sfloat     = 97
	vkFormatB10G11R11UfloatPack32  = 122

	vkFormatFeatureAccelVertexBufferBitKHR = 0x20000000

	// Image / sampler constants.
	vkImageCreateCubeCompatibleBit = 0x00000010
	vkImageType2D                  = 1
	vkImageType3D                  = 2
	vkImageTilingOptimal           = 0
	vkImageUsageTransferSrcBit     = 0x00000001
	vkImageUsageTransferDstBit     = 0x00000002
	vkImageUsageSampledBit         = 0x00000004
	vkImageUsageStorageBit         = 0x00000008
	vkSampleCount1Bit              = 0x00000001

	vkImageLayoutUndefined             = 0
	vkImageLayoutGeneral               = 1
	vkImageLayoutShaderReadOnlyOptimal = 5
	vkImageLayoutTransferSrcOptimal    = 6
	vkImageLayoutTransferDstOptimal    = 7

	vkImageViewType2D      = 1
	vkImageViewType3D      = 2
	vkImageViewTypeCube    = 3
	vkImageViewType2DArray = 5
	vkImageAspectColorBit  = 0x00000001

	vkFilterNearest              = 0
	vkFilterLinear               = 1
	vkSamplerMipmapModeNearest   = 0
	vkSamplerMipmapModeLinear    = 1
	vkSamplerAddrRepeat          = 0
	vkSamplerAddrMirroredRepeat  = 1
	vkSamplerAddrClampToEdge     = 2
	vkBorderColorFloatTransBlack = 0

	vkQueueFamilyIgnored uint32 = ^uint32(0)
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

type vkPhysicalDeviceLimits struct {
	maxImageDimension1D                             uint32
	maxImageDimension2D                             uint32
	maxImageDimension3D                             uint32
	maxImageDimensionCube                           uint32
	maxImageArrayLayers                             uint32
	maxTexelBufferElements                          uint32
	maxUniformBufferRange                           uint32
	maxStorageBufferRange                           uint32
	maxPushConstantsSize                            uint32
	maxMemoryAllocationCount                        uint32
	maxSamplerAllocationCount                       uint32
	_                                               uint32
	bufferImageGranularity                          uint64
	sparseAddressSpaceSize                          uint64
	maxBoundDescriptorSets                          uint32
	maxPerStageDescriptorSamplers                   uint32
	maxPerStageDescriptorUniformBuffers             uint32
	maxPerStageDescriptorStorageBuffers             uint32
	maxPerStageDescriptorSampledImages              uint32
	maxPerStageDescriptorStorageImages              uint32
	maxPerStageDescriptorInputAttachments           uint32
	maxPerStageResources                            uint32
	maxDescriptorSetSamplers                        uint32
	maxDescriptorSetUniformBuffers                  uint32
	maxDescriptorSetUniformBuffersDynamic           uint32
	maxDescriptorSetStorageBuffers                  uint32
	maxDescriptorSetStorageBuffersDynamic           uint32
	maxDescriptorSetSampledImages                   uint32
	maxDescriptorSetStorageImages                   uint32
	maxDescriptorSetInputAttachments                uint32
	maxVertexInputAttributes                        uint32
	maxVertexInputBindings                          uint32
	maxVertexInputAttributeOffset                   uint32
	maxVertexInputBindingStride                     uint32
	maxVertexOutputComponents                       uint32
	maxTessellationGenerationLevel                  uint32
	maxTessellationPatchSize                        uint32
	maxTessellationControlPerVertexInputComponents  uint32
	maxTessellationControlPerVertexOutputComponents uint32
	maxTessellationControlPerPatchOutputComponents  uint32
	maxTessellationControlTotalOutputComponents     uint32
	maxTessellationEvaluationInputComponents        uint32
	maxTessellationEvaluationOutputComponents       uint32
	maxGeometryShaderInvocations                    uint32
	maxGeometryInputComponents                      uint32
	maxGeometryOutputComponents                     uint32
	maxGeometryOutputVertices                       uint32
	maxGeometryTotalOutputComponents                uint32
	maxFragmentInputComponents                      uint32
	maxFragmentOutputAttachments                    uint32
	maxFragmentDualSrcAttachments                   uint32
	maxFragmentCombinedOutputResources              uint32
	maxComputeSharedMemorySize                      uint32
	maxComputeWorkGroupCount                        [3]uint32
	maxComputeWorkGroupInvocations                  uint32
	maxComputeWorkGroupSize                         [3]uint32
	subPixelPrecisionBits                           uint32
	subTexelPrecisionBits                           uint32
	mipmapPrecisionBits                             uint32
	maxDrawIndexedIndexValue                        uint32
	maxDrawIndirectCount                            uint32
	maxSamplerLodBias                               float32
	maxSamplerAnisotropy                            float32
	maxViewports                                    uint32
	maxViewportDimensions                           [2]uint32
	viewportBoundsRange                             [2]float32
	viewportSubPixelBits                            uint32
	_                                               uint32
	minMemoryMapAlignment                           uintptr
	minTexelBufferOffsetAlignment                   uint64
	minUniformBufferOffsetAlignment                 uint64
	minStorageBufferOffsetAlignment                 uint64
	minTexelOffset                                  int32
	maxTexelOffset                                  uint32
	minTexelGatherOffset                            int32
	maxTexelGatherOffset                            uint32
	minInterpolationOffset                          float32
	maxInterpolationOffset                          float32
	subPixelInterpolationOffsetBits                 uint32
	maxFramebufferWidth                             uint32
	maxFramebufferHeight                            uint32
	maxFramebufferLayers                            uint32
	framebufferColorSampleCounts                    uint32
	framebufferDepthSampleCounts                    uint32
	framebufferStencilSampleCounts                  uint32
	framebufferNoAttachmentsSampleCounts            uint32
	maxColorAttachments                             uint32
	sampledImageColorSampleCounts                   uint32
	sampledImageIntegerSampleCounts                 uint32
	sampledImageDepthSampleCounts                   uint32
	sampledImageStencilSampleCounts                 uint32
	storageImageSampleCounts                        uint32
	maxSampleMaskWordSize                           uint32
	timestampComputeAndGraphics                     uint32
	timestampPeriod                                 float32
	maxClipDistances                                uint32
	maxCullDistances                                uint32
	maxCombinedClipAndCullDistances                 uint32
	discreteQueuePriorities                         uint32
	pointSizeRange                                  [2]float32
	lineWidthRange                                  [2]float32
	pointSizeGranularity                            float32
	lineWidthGranularity                            float32
	strictLines                                     uint32
	standardSampleLocations                         uint32
	_                                               uint32
	optimalBufferCopyOffsetAlignment                uint64
	optimalBufferCopyRowPitchAlignment              uint64
	nonCoherentAtomSize                             uint64
}

type vkPhysicalDeviceSparseProperties struct {
	residencyStandard2DBlockShape            uint32
	residencyStandard2DMultisampleBlockShape uint32
	residencyStandard3DBlockShape            uint32
	residencyAlignedMipSize                  uint32
	residencyNonResidentStrict               uint32
}

type vkPhysicalDeviceProperties struct {
	apiVersion        uint32
	driverVersion     uint32
	vendorID          uint32
	deviceID          uint32
	deviceType        uint32
	deviceName        [256]byte
	pipelineCacheUUID [16]byte
	_                 uint32
	limits            vkPhysicalDeviceLimits
	sparseProperties  vkPhysicalDeviceSparseProperties
	_                 uint32
}

type vkPhysicalDeviceProperties2 struct {
	sType      uint32
	_          uint32
	pNext      uintptr
	properties vkPhysicalDeviceProperties
}

type vkPhysicalDeviceFeatures struct {
	flags [55]uint32
}

type vkPhysicalDeviceFeatures2 struct {
	sType    uint32
	_        uint32
	pNext    uintptr
	features vkPhysicalDeviceFeatures
	_        uint32
}

type vkPhysicalDeviceAccelPropsKHR struct {
	sType                                                      uint32
	_                                                          uint32
	pNext                                                      uintptr
	maxGeometryCount                                           uint64
	maxInstanceCount                                           uint64
	maxPrimitiveCount                                          uint64
	maxPerStageDescriptorAccelerationStructures                uint32
	maxPerStageDescriptorUpdateAfterBindAccelerationStructures uint32
	maxDescriptorSetAccelerationStructures                     uint32
	maxDescriptorSetUpdateAfterBindAccelerationStructures      uint32
	minAccelerationStructureScratchOffsetAlignment             uint32
	_                                                          uint32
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

type vkFormatProperties struct {
	linearTilingFeatures  uint32
	optimalTilingFeatures uint32
	bufferFeatures        uint32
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

type vkRayQueryFeatsKHR struct {
	sType    uint32
	_        uint32
	pNext    uintptr
	rayQuery uint32
	_        uint32
}

type vkAccelStructFeatsKHR struct {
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

type vkMemoryAllocateFlagsInfo struct {
	sType      uint32
	_          uint32
	pNext      uintptr
	flags      uint32
	deviceMask uint32
}

type vkMemoryAllocateInfo struct {
	sType           uint32
	_               uint32
	pNext           uintptr
	allocationSize  uint64
	memoryTypeIndex uint32
	_               uint32
}

type vkBufferDeviceAddressInfo struct {
	sType  uint32
	_      uint32
	pNext  uintptr
	buffer uint64
}

type vkBufferCopy struct {
	srcOffset uint64
	dstOffset uint64
	size      uint64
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

type vkPipelineCacheCreateInfo struct {
	sType           uint32
	_               uint32
	pNext           uintptr
	flags           uint32
	_               uint32
	initialDataSize uintptr
	pInitialData    uintptr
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

type vkDescriptorImageInfo struct {
	sampler     uint64
	imageView   uint64
	imageLayout uint32
	_           uint32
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

type vkWriteDescriptorSetAccelKHR struct {
	sType                      uint32
	_                          uint32
	pNext                      uintptr
	accelerationStructureCount uint32
	_                          uint32
	pAccelerationStructures    uintptr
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

type vkMemoryBarrier struct {
	sType         uint32
	_             uint32
	pNext         uintptr
	srcAccessMask uint32
	dstAccessMask uint32
}

type vkImageSubresourceRange struct {
	aspectMask     uint32
	baseMipLevel   uint32
	levelCount     uint32
	baseArrayLayer uint32
	layerCount     uint32
}

type vkImageSubresourceLayers struct {
	aspectMask     uint32
	mipLevel       uint32
	baseArrayLayer uint32
	layerCount     uint32
}

type vkImageMemoryBarrier struct {
	sType               uint32
	_                   uint32
	pNext               uintptr
	srcAccessMask       uint32
	dstAccessMask       uint32
	oldLayout           uint32
	newLayout           uint32
	srcQueueFamilyIndex uint32
	dstQueueFamilyIndex uint32
	image               uint64
	subresourceRange    vkImageSubresourceRange
	_                   uint32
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

// Acceleration structure structs (VK_KHR_acceleration_structure).

type vkAccelGeometryTrianglesDataKHR struct {
	sType         uint32
	_             uint32
	pNext         uintptr
	vertexFormat  uint32
	_             uint32
	vertexData    uint64
	vertexStride  uint64
	maxVertex     uint32
	indexType     uint32
	indexData     uint64
	transformData uint64
}

type vkAccelGeometryInstancesDataKHR struct {
	sType           uint32
	_               uint32
	pNext           uintptr
	arrayOfPointers uint32
	_               uint32
	data            uint64
}

type vkAccelGeometryKHR struct {
	sType        uint32
	_            uint32
	pNext        uintptr
	geometryType uint32
	_            uint32
	// Union of TrianglesDataKHR (64B), AabbsDataKHR (32B), InstancesDataKHR (32B).
	geometry [64]byte
	flags    uint32
	_        uint32
}

type vkAccelBuildGeometryInfoKHR struct {
	sType                    uint32
	_                        uint32
	pNext                    uintptr
	typ                      uint32
	flags                    uint32
	mode                     uint32
	_                        uint32
	srcAccelerationStructure uint64
	dstAccelerationStructure uint64
	geometryCount            uint32
	_                        uint32
	pGeometries              uintptr
	ppGeometries             uintptr
	scratchData              uint64
}

type vkAccelBuildRangeInfoKHR struct {
	primitiveCount  uint32
	primitiveOffset uint32
	firstVertex     uint32
	transformOffset uint32
}

type vkAccelBuildSizesInfoKHR struct {
	sType                     uint32
	_                         uint32
	pNext                     uintptr
	accelerationStructureSize uint64
	updateScratchSize         uint64
	buildScratchSize          uint64
}

type vkAccelCreateInfoKHR struct {
	sType         uint32
	_             uint32
	pNext         uintptr
	createFlags   uint32
	_             uint32
	buffer        uint64
	offset        uint64
	size          uint64
	typ           uint32
	_             uint32
	deviceAddress uint64
}

type vkAccelDeviceAddressInfoKHR struct {
	sType                 uint32
	_                     uint32
	pNext                 uintptr
	accelerationStructure uint64
}

// Image & sampler structs for compute textures.

type vkExtent3D struct {
	width  uint32
	height uint32
	depth  uint32
}

type vkOffset3D struct {
	x int32
	y int32
	z int32
}

type vkImageCreateInfo struct {
	sType                 uint32
	_                     uint32
	pNext                 uintptr
	flags                 uint32
	imageType             uint32
	format                uint32
	extent                vkExtent3D
	mipLevels             uint32
	arrayLayers           uint32
	samples               uint32
	tiling                uint32
	usage                 uint32
	sharingMode           uint32
	queueFamilyIndexCount uint32
	_                     uint32
	pQueueFamilyIndices   uintptr
	initialLayout         uint32
	_                     uint32
}

type vkComponentMapping struct {
	r, g, b, a uint32
}

type vkImageViewCreateInfo struct {
	sType            uint32
	_                uint32
	pNext            uintptr
	flags            uint32
	_                uint32
	image            uint64
	viewType         uint32
	format           uint32
	components       vkComponentMapping
	subresourceRange vkImageSubresourceRange
	_                uint32
}

type vkSamplerCreateInfo struct {
	sType                   uint32
	_                       uint32
	pNext                   uintptr
	flags                   uint32
	magFilter               uint32
	minFilter               uint32
	mipmapMode              uint32
	addressModeU            uint32
	addressModeV            uint32
	addressModeW            uint32
	mipLodBias              float32
	anisotropyEnable        uint32
	maxAnisotropy           float32
	compareEnable           uint32
	compareOp               uint32
	minLod                  float32
	maxLod                  float32
	borderColor             uint32
	unnormalizedCoordinates uint32
	_                       uint32
}

type vkBufferImageCopy struct {
	bufferOffset      uint64
	bufferRowLength   uint32
	bufferImageHeight uint32
	imageSubresource  vkImageSubresourceLayers
	imageOffset       vkOffset3D
	imageExtent       vkExtent3D
}

type vkImageCopy struct {
	srcSubresource vkImageSubresourceLayers
	srcOffset      vkOffset3D
	dstSubresource vkImageSubresourceLayers
	dstOffset      vkOffset3D
	extent         vkExtent3D
}

func cstr(s string) *byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return &b[0]
}

func cstrToGo(b []byte) string {
	if i := slices.Index(b, 0); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}

func isSoftwareVulkanDevice(deviceType uint32, name string) bool {
	if deviceType == vkPhysDevCPU {
		return true
	}
	low := strings.ToLower(name)
	for _, needle := range []string{
		"llvmpipe",
		"lavapipe",
		"swiftshader",
		"softpipe",
		"swrast",
		"microsoft basic render driver",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

func vkVendorName(vendorID uint32) string {
	switch vendorID {
	case 0x10DE:
		return "NVIDIA"
	case 0x1002:
		return "AMD"
	case 0x8086:
		return "Intel"
	case 0x5143:
		return "Qualcomm"
	case 0x13B5:
		return "ARM"
	case 0x1010:
		return "Imagination"
	case 0x106B:
		return "Apple"
	case 0x144D:
		return "Samsung"
	default:
		return ""
	}
}

func alignUp64(v, align uint64) uint64 {
	if align <= 1 {
		return v
	}
	return (v + align - 1) &^ (align - 1)
}
