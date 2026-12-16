package vkgpu

import (
	"encoding/binary"
	"math"
	"testing"
	"unsafe"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/shader/wgsl"
)

func TestVulkanABIStructLayouts(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("64-bit ABI layout assertions")
	}
	checks := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"vkPhysicalDeviceLimits.size", unsafe.Sizeof(vkPhysicalDeviceLimits{}), 504},
		{"vkPhysicalDeviceLimits.maxComputeWorkGroupCount", unsafe.Offsetof(vkPhysicalDeviceLimits{}.maxComputeWorkGroupCount), 220},
		{"vkPhysicalDeviceLimits.maxComputeWorkGroupInvocations", unsafe.Offsetof(vkPhysicalDeviceLimits{}.maxComputeWorkGroupInvocations), 232},
		{"vkPhysicalDeviceLimits.maxComputeWorkGroupSize", unsafe.Offsetof(vkPhysicalDeviceLimits{}.maxComputeWorkGroupSize), 236},
		{"vkPhysicalDeviceLimits.minMemoryMapAlignment", unsafe.Offsetof(vkPhysicalDeviceLimits{}.minMemoryMapAlignment), 304},
		{"vkPhysicalDeviceLimits.minUniformBufferOffsetAlignment", unsafe.Offsetof(vkPhysicalDeviceLimits{}.minUniformBufferOffsetAlignment), 320},
		{"vkPhysicalDeviceLimits.timestampPeriod", unsafe.Offsetof(vkPhysicalDeviceLimits{}.timestampPeriod), 424},
		{"vkPhysicalDeviceLimits.nonCoherentAtomSize", unsafe.Offsetof(vkPhysicalDeviceLimits{}.nonCoherentAtomSize), 496},
		{"vkPhysicalDeviceProperties.size", unsafe.Sizeof(vkPhysicalDeviceProperties{}), 824},
		{"vkPhysicalDeviceProperties.deviceName", unsafe.Offsetof(vkPhysicalDeviceProperties{}.deviceName), 20},
		{"vkPhysicalDeviceProperties.limits", unsafe.Offsetof(vkPhysicalDeviceProperties{}.limits), 296},
		{"vkPhysicalDeviceProperties.sparseProperties", unsafe.Offsetof(vkPhysicalDeviceProperties{}.sparseProperties), 800},
		{"vkPhysicalDeviceAccelPropsKHR.size", unsafe.Sizeof(vkPhysicalDeviceAccelPropsKHR{}), 64},
		{"vkPhysicalDeviceAccelPropsKHR.minScratchAlign", unsafe.Offsetof(vkPhysicalDeviceAccelPropsKHR{}.minAccelerationStructureScratchOffsetAlignment), 56},
		{"vkAccelGeometryTrianglesDataKHR.size", unsafe.Sizeof(vkAccelGeometryTrianglesDataKHR{}), 64},
		{"vkAccelGeometryInstancesDataKHR.size", unsafe.Sizeof(vkAccelGeometryInstancesDataKHR{}), 32},
		{"vkAccelGeometryKHR.size", unsafe.Sizeof(vkAccelGeometryKHR{}), 96},
		{"vkAccelGeometryKHR.geometry", unsafe.Offsetof(vkAccelGeometryKHR{}.geometry), 24},
		{"vkAccelGeometryKHR.flags", unsafe.Offsetof(vkAccelGeometryKHR{}.flags), 88},
		{"vkAccelBuildGeometryInfoKHR.size", unsafe.Sizeof(vkAccelBuildGeometryInfoKHR{}), 80},
		{"vkAccelBuildRangeInfoKHR.size", unsafe.Sizeof(vkAccelBuildRangeInfoKHR{}), 16},
		{"vkAccelBuildSizesInfoKHR.size", unsafe.Sizeof(vkAccelBuildSizesInfoKHR{}), 40},
		{"vkAccelCreateInfoKHR.size", unsafe.Sizeof(vkAccelCreateInfoKHR{}), 64},
		{"vkAccelDeviceAddressInfoKHR.size", unsafe.Sizeof(vkAccelDeviceAddressInfoKHR{}), 24},
		{"vkWriteDescriptorSetAccelKHR.size", unsafe.Sizeof(vkWriteDescriptorSetAccelKHR{}), 32},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

func TestIsSoftwareVulkanDevice(t *testing.T) {
	cases := []struct {
		typ  uint32
		name string
		want bool
	}{
		{vkPhysDevCPU, "llvmpipe (LLVM 18.1.3, 256 bits)", true},
		{vkPhysDevCPU, "Any CPU Device", true},
		{vkPhysDevOther, "SwiftShader Device (Subzero)", true},
		{vkPhysDevOther, "lavapipe", true},
		{vkPhysDevVirtualGPU, "Microsoft Basic Render Driver", true},
		{vkPhysDevDiscreteGPU, "NVIDIA GeForce RTX 5080", false},
		{vkPhysDevIntegratedGPU, "Adreno (TM) 750", false},
		{vkPhysDevIntegratedGPU, "Mali-G720", false},
		{vkPhysDevDiscreteGPU, "AMD Radeon RX 7900 XTX", false},
	}
	for _, tc := range cases {
		if got := isSoftwareVulkanDevice(tc.typ, tc.name); got != tc.want {
			t.Errorf("isSoftwareVulkanDevice(%d, %q) = %v, want %v", tc.typ, tc.name, got, tc.want)
		}
	}
}

func TestVulkanHeadlessDynamicUniformIndirectAndManyStorageBuffers(t *testing.T) {
	var errs []*driver.GPUEvent
	readbacks := map[uint64]*driver.GPUEvent{}
	h, err := NewHeadless(driver.GPUViewConfig{
		ColorFormat: driver.GPUFormatRGBA8Unorm,
	}, 1, 1, func(ev *driver.GPUEvent) {
		switch ev.Kind {
		case driver.GPUEventError:
			errs = append(errs, ev)
		case driver.GPUEventReadback:
			readbacks[ev.ReadbackID] = ev
		}
	})
	if err != nil {
		t.Skipf("no hardware Vulkan compute device: %v", err)
	}
	defer h.Release()

	ready := h.Ready()
	t.Logf("Vulkan adapter: %s (%s) RayQuery=%v RayQueryHardware=%v",
		ready.Adapter.Description, ready.Adapter.Vendor, ready.Features.RayQuery, ready.Features.RayQueryHardware)
	if ready.Adapter.API != driver.GPUAPIVulkan {
		t.Fatalf("Adapter.API = %q, want %q", ready.Adapter.API, driver.GPUAPIVulkan)
	}
	if !ready.Features.Compute || !ready.Features.StorageBuffers {
		t.Fatalf("expected Compute and StorageBuffers true, got %+v", ready.Features)
	}

	// Test dynamic uniform offset + indirect dispatch + 18 storage buffers in one bind group.
	const src = `
struct Params {
	scale: u32,
	bias: u32,
	pad0: u32,
	pad1: u32,
}

@group(0) @binding(0) var<uniform> params: Params;
@group(0) @binding(1) var<storage, read> s0: array<u32>;
@group(0) @binding(2) var<storage, read> s1: array<u32>;
@group(0) @binding(3) var<storage, read> s2: array<u32>;
@group(0) @binding(4) var<storage, read> s3: array<u32>;
@group(0) @binding(5) var<storage, read> s4: array<u32>;
@group(0) @binding(6) var<storage, read> s5: array<u32>;
@group(0) @binding(7) var<storage, read> s6: array<u32>;
@group(0) @binding(8) var<storage, read> s7: array<u32>;
@group(0) @binding(9) var<storage, read> s8: array<u32>;
@group(0) @binding(10) var<storage, read> s9: array<u32>;
@group(0) @binding(11) var<storage, read> s10: array<u32>;
@group(0) @binding(12) var<storage, read> s11: array<u32>;
@group(0) @binding(13) var<storage, read> s12: array<u32>;
@group(0) @binding(14) var<storage, read> s13: array<u32>;
@group(0) @binding(15) var<storage, read> s14: array<u32>;
@group(0) @binding(16) var<storage, read> s15: array<u32>;
@group(0) @binding(17) var<storage, read_write> indirectArgs: array<u32>;
@group(0) @binding(18) var<storage, read_write> outBuf: array<u32>;

@compute @workgroup_size(1)
fn write_args() {
	indirectArgs[0] = 4u;
	indirectArgs[1] = 1u;
	indirectArgs[2] = 1u;
}

@compute @workgroup_size(1)
fn sum_many(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	let sum = s0[i] + s1[i] + s2[i] + s3[i] + s4[i] + s5[i] + s6[i] + s7[i] +
		s8[i] + s9[i] + s10[i] + s11[i] + s12[i] + s13[i] + s14[i] + s15[i];
	outBuf[i] = sum * params.scale + params.bias;
}
`
	pp, err := wgsl.CompilePipeline(src)
	if err != nil {
		t.Fatalf("wgsl.CompilePipeline: %v", err)
	}
	progWrite, err := pp.SelectEntries("", "", "write_args")
	if err != nil {
		t.Fatalf("SelectEntries write_args: %v", err)
	}
	progSum, err := pp.SelectEntries("", "", "sum_many")
	if err != nil {
		t.Fatalf("SelectEntries sum_many: %v", err)
	}

	align := uint64(max(ready.Limits.MinUniformBufferAlignment, 256))
	paramsData := make([]byte, align*2)
	// Slot 0: scale=2, bias=10; Slot 1: scale=3, bias=100.
	binary.LittleEndian.PutUint32(paramsData[0:], 2)
	binary.LittleEndian.PutUint32(paramsData[4:], 10)
	binary.LittleEndian.PutUint32(paramsData[align:], 3)
	binary.LittleEndian.PutUint32(paramsData[align+4:], 100)

	var ops []driver.GPUResourceOp
	ops = append(ops, driver.GPUResourceOp{
		Kind: driver.GPUOpCreateBuffer,
		ID:   1,
		Buffer: &driver.GPUBufferDesc{
			Size:  uint64(len(paramsData)),
			Usage: driver.GPUBufferUniform | driver.GPUBufferCopyDst,
			Data:  paramsData,
		},
	})
	for i := range 16 {
		b := make([]byte, 16)
		for k := range 4 {
			binary.LittleEndian.PutUint32(b[k*4:], uint32(i+1+k))
		}
		ops = append(ops, driver.GPUResourceOp{
			Kind: driver.GPUOpCreateBuffer,
			ID:   driver.GPUID(10 + i),
			Buffer: &driver.GPUBufferDesc{
				Size:  16,
				Usage: driver.GPUBufferStorage | driver.GPUBufferCopyDst,
				Data:  b,
			},
		})
	}
	// Indirect args buffer (ID 30) and output buffer (ID 31).
	ops = append(ops,
		driver.GPUResourceOp{
			Kind: driver.GPUOpCreateBuffer,
			ID:   30,
			Buffer: &driver.GPUBufferDesc{
				Size:  16,
				Usage: driver.GPUBufferStorage | driver.GPUBufferIndirect | driver.GPUBufferCopySrc,
			},
		},
		driver.GPUResourceOp{
			Kind: driver.GPUOpCreateBuffer,
			ID:   31,
			Buffer: &driver.GPUBufferDesc{
				Size:  16,
				Usage: driver.GPUBufferStorage | driver.GPUBufferCopySrc,
			},
		},
	)

	layoutEntries := []driver.GPUBindGroupLayoutEntry{
		{Binding: 0, Visibility: driver.GPUStageCompute, Type: driver.GPUBindingUniform, HasDynamicOffset: true},
	}
	groupEntries := []driver.GPUBindGroupEntry{
		{Binding: 0, Buffer: 1, Offset: 0, Size: 16},
	}
	for i := range 16 {
		layoutEntries = append(layoutEntries, driver.GPUBindGroupLayoutEntry{
			Binding: uint32(1 + i), Visibility: driver.GPUStageCompute, Type: driver.GPUBindingStorageRead,
		})
		groupEntries = append(groupEntries, driver.GPUBindGroupEntry{
			Binding: uint32(1 + i), Buffer: driver.GPUID(10 + i),
		})
	}
	layoutEntries = append(layoutEntries,
		driver.GPUBindGroupLayoutEntry{Binding: 17, Visibility: driver.GPUStageCompute, Type: driver.GPUBindingStorage},
		driver.GPUBindGroupLayoutEntry{Binding: 18, Visibility: driver.GPUStageCompute, Type: driver.GPUBindingStorage},
	)
	groupEntries = append(groupEntries,
		driver.GPUBindGroupEntry{Binding: 17, Buffer: 30},
		driver.GPUBindGroupEntry{Binding: 18, Buffer: 31},
	)

	ops = append(ops,
		driver.GPUResourceOp{
			Kind:            driver.GPUOpCreateBindGroupLayout,
			ID:              40,
			BindGroupLayout: &driver.GPUBindGroupLayoutDesc{Entries: layoutEntries},
		},
		driver.GPUResourceOp{
			Kind:      driver.GPUOpCreateBindGroup,
			ID:        41,
			BindGroup: &driver.GPUBindGroupDesc{Layout: 40, Entries: groupEntries},
		},
		driver.GPUResourceOp{
			Kind: driver.GPUOpCreateComputePipeline,
			ID:   50,
			ComputePipeline: &driver.GPUComputePipelineDesc{
				Compute: driver.GPUShaderStage{IR: progWrite, EntryPoint: "write_args"},
				Layouts: []driver.GPUID{40},
			},
		},
		driver.GPUResourceOp{
			Kind: driver.GPUOpCreateComputePipeline,
			ID:   51,
			ComputePipeline: &driver.GPUComputePipelineDesc{
				Compute: driver.GPUShaderStage{IR: progSum, EntryPoint: "sum_many"},
				Layouts: []driver.GPUID{40},
			},
		},
	)

	// Submit: write indirect args -> dispatch indirect with dynamic uniform offset = align (scale=3, bias=100) -> readback.
	h.Submit(driver.GPUFrame{
		Ops: append(ops, driver.GPUResourceOp{
			Kind:         driver.GPUOpReadBuffer,
			ID:           31,
			Offset:       0,
			ReadbackID:   1,
			ReadbackSize: 16,
		}),
		Passes: []driver.GPUPass{{
			IsCompute: true,
			Commands: []driver.GPUCommand{
				{Kind: driver.GPUCmdSetComputePipeline, ID: 50},
				{Kind: driver.GPUCmdSetBindGroup, Slot: 0, ID: 41, DynamicOffsets: []uint32{0}},
				{Kind: driver.GPUCmdDispatch, U0: 1, U1: 1, U2: 1},
				{Kind: driver.GPUCmdSetComputePipeline, ID: 51},
				{Kind: driver.GPUCmdSetBindGroup, Slot: 0, ID: 41, DynamicOffsets: []uint32{uint32(align)}},
				{Kind: driver.GPUCmdDispatchIndirect, ID: 30, Offset: 0},
			},
		}},
	})
	h.Wait()
	if len(errs) > 0 {
		t.Fatalf("Vulkan GPU errors: %+v", errs)
	}
	rb := readbacks[1]
	if rb == nil || rb.Message != "" || len(rb.Pixels) != 16 {
		t.Fatalf("unexpected readback: %+v", rb)
	}
	// For index k in 0..3: sum(i+1+k for i=0..15) = 136 + 16*k; result = sum*3 + 100.
	for k := range 4 {
		got := binary.LittleEndian.Uint32(rb.Pixels[k*4:])
		want := uint32((136+16*k)*3 + 100)
		if got != want {
			t.Errorf("out[%d] = %d, want %d", k, got, want)
		}
	}
	_ = math.NaN
}
