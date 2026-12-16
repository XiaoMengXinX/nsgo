//go:build windows

package windows

import (
	"errors"
	"syscall"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestD3D11HeadlessHardwareAdapter(t *testing.T) {
	t.Run("WARP", func(t *testing.T) {
		// Exercise the software case even on a machine with a real GPU.
		d3d, err := createD3D(d3dDriverWARP)
		if err != nil {
			t.Fatal(err)
		}
		cfg := driver.GPUViewConfig{
			ColorFormat:    driver.GPUFormatRGBA8Unorm,
			SampleCount:    1,
			FramesInFlight: gpu.DefaultFramesInFlight,
		}
		h, err := mountGPUHeadless(d3d, cfg, 1, 1, func(*driver.GPUEvent) {})
		if h != nil {
			defer h.Release()
		}
		if h != nil || !errors.Is(err, errD3D11SoftwareAdapter) {
			t.Fatalf("mountGPUHeadless on WARP: renderer created = %t, error = %v; want software adapter rejection", h != nil, err)
		}
	})

	t.Run("default adapter", func(t *testing.T) {
		// D3D_DRIVER_TYPE_HARDWARE alone does not tell us whether the OS chose WARP.
		var desc dxgiAdapterDesc
		d3d, createErr := createD3D(d3dDriverHardware)
		if createErr == nil {
			err := readD3D11AdapterDesc(d3d, &desc)
			d3d.release()
			if err != nil {
				t.Fatal(err)
			}
		}

		r, err := gpu.NewHardwareRenderer(1, 1, gpu.FormatUndefined)
		if r != nil {
			defer r.Close()
		}
		if createErr != nil || (desc.vendorID == 0x1414 && desc.deviceID == 0x008c) || d3dCompile.Find() != nil {
			if r != nil || !errors.Is(err, gpu.ErrUnsupported) {
				t.Fatalf("NewHardwareRenderer without a usable hardware adapter: renderer created = %t, error = %v; want ErrUnsupported", r != nil, err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		adapter := r.Device().Adapter()
		switch adapter.API {
		case gpu.APIVulkan:
			if adapter.Description == "" {
				t.Errorf("hardware renderer Vulkan adapter missing description: %+v", adapter)
			}
			if !r.Device().SupportsCompute() {
				t.Errorf("hardware renderer Vulkan adapter does not report compute support")
			}
		case gpu.APIOpenGL:
			if adapter.Description == "" {
				t.Errorf("hardware renderer OpenGL adapter missing description: %+v", adapter)
			}
			if !r.Device().SupportsCompute() {
				t.Errorf("hardware renderer OpenGL adapter does not report compute support")
			}
		case gpu.APIDirect3D11:
			if adapter.Vendor != dxgiVendorName(desc.vendorID) || adapter.Description != syscall.UTF16ToString(desc.description[:]) {
				t.Errorf("hardware renderer adapter = %+v; want Direct3D 11 on the default adapter", adapter)
			}
		default:
			t.Errorf("hardware renderer adapter = %+v; want Vulkan, OpenGL, or Direct3D 11", adapter)
		}
	})
}
