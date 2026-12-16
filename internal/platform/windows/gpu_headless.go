//go:build windows

package windows

import (
	"context"
	"errors"
	"sync"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/imagedecode"
	"github.com/nsgo-dev/nsgo/internal/platform/imageload"
	"github.com/nsgo-dev/nsgo/internal/platform/vkgpu"
)

func loadImageBytes(ctx context.Context, src driver.ImageSource) ([]byte, error) {
	return imageload.Load(ctx, src, nil)
}

// headlessGPU is a Direct3D 11 device of no view, which gpu.HardwareRenderer draws with. It runs frames as a GPU view's controller does, on a hardware device of its own rather than the windows' shared one, so renderers on several goroutines never share an immediate context. Direct3D 11 has no thread affinity: frames run on the goroutine that submits them, one at a time.
type headlessGPU struct {
	mu           sync.Mutex
	g            *gfx
	ctrl         *d3dGPUController
	ready        *driver.GPUEvent
	emit         func(*driver.GPUEvent)
	sourceCtx    context.Context
	sourceCancel context.CancelFunc
	sourceWG     sync.WaitGroup
}

var _ driver.GPUHeadless = (*headlessGPU)(nil)

// init gives gpu.HardwareRenderer the host's device. Only a renderer calls headlessHost's method, so a program without one links none of it.
func init() { driver.GPUHeadlessHost = headlessHost{} }

type headlessHost struct{}

func (headlessHost) NewGPUHeadless(cfg driver.GPUViewConfig, width, height int, emit func(*driver.GPUEvent)) (driver.GPUHeadless, error) {
	// For compute-only 1x1 headless sessions without a depth buffer, prefer hardware
	// Vulkan 1.2+ compute (and VK_KHR_ray_query / VK_KHR_acceleration_structure when
	// present), falling back cleanly to WGL OpenGL 4.3+ and Direct3D 11 (#4695).
	if width == 1 && height == 1 && cfg.DepthFormat == driver.GPUFormatUndefined {
		if vk, err := vkgpu.NewHeadless(cfg, width, height, emit); err == nil {
			return vk, nil
		}
	}
	// Prefer hardware OpenGL 4.3+ Core via WGL so large WGSL compute kernels
	// compile through the vendor's native compiler instead of Direct3D 11's FXC (#4738).
	if r, err := newWGLRunner(cfg, width, height, emit, nil); err == nil {
		return r, nil
	}
	h, err := newGPUHeadless(cfg, width, height, emit)
	if err != nil {
		return nil, err
	}
	return h, nil
}

var errD3D11SoftwareAdapter = errors.New("the Direct3D 11 adapter is the Microsoft Basic Render Driver (WARP)")

// newGPUHeadless makes a Direct3D 11 device of no view whose surface is width by height pixels of cfg's depth and sample count, from any goroutine. emit reports its events on the goroutine that submits. It fails where the machine has no hardware Direct3D 11 adapter: WARP, Windows' software one, is no hardware GPU.
func newGPUHeadless(cfg driver.GPUViewConfig, width, height int, emit func(*driver.GPUEvent)) (*headlessGPU, error) {
	if err := d3dCompile.Find(); err != nil {
		return nil, err
	}
	d3d, err := createD3D(d3dDriverHardware)
	if err != nil {
		return nil, err
	}
	return mountGPUHeadless(d3d, cfg, width, height, emit)
}

// mountGPUHeadless takes ownership of d3d, including on failure.
func mountGPUHeadless(d3d *comObject, cfg driver.GPUViewConfig, width, height int, emit func(*driver.GPUEvent)) (*headlessGPU, error) {
	var desc dxgiAdapterDesc
	if err := readD3D11AdapterDesc(d3d, &desc); err != nil {
		d3d.release()
		return nil, err
	}
	// Even D3D_DRIVER_TYPE_HARDWARE can return WARP on a GPU-less machine.
	if desc.vendorID == 0x1414 && desc.deviceID == 0x008c {
		d3d.release()
		return nil, errD3D11SoftwareAdapter
	}
	// A device's immediate context takes one caller at a time; the lock below keeps that, and the protection keeps a debugger's or driver's thread out too.
	if mt := d3d.query(&iidD3D11Multithread); mt != nil {
		mt.call(multithreadSetProtected, 1)
		mt.release()
	}
	sctx, scancel := context.WithCancel(context.Background())
	h := &headlessGPU{g: &gfx{d3d: d3d}, emit: emit, sourceCtx: sctx, sourceCancel: scancel}
	var failure string
	h.ctrl = newD3DGPUController(&d3d11NativeOps{own: h.g}, func(ev *driver.GPUEvent) {
		switch {
		case ev.Kind == driver.GPUEventDeviceReady && h.ready == nil:
			h.ready = ev
		case h.ready == nil && ev.Kind == driver.GPUEventError:
			failure = ev.Message
		default:
			emit(ev)
		}
	})
	h.ctrl.Configure(cfg)
	if !h.ctrl.MountOrResize(uint32(width), uint32(height)) || h.ready == nil {
		h.release()
		if failure == "" {
			failure = "Direct3D 11 could not make the surface"
		}
		return nil, errors.New(failure)
	}
	return h, nil
}

// Ready returns the device's GPUEventDeviceReady.
func (h *headlessGPU) Ready() *driver.GPUEvent { return h.ready }

// Submit runs frame. Direct3D 11's immediate context copies what the frame holds, so its sender may reuse that memory once Submit returns.
func (h *headlessGPU) Submit(frame driver.GPUFrame) {
	frame, sources := imagedecode.SplitTextureSourceOps(frame)
	maxDim := uint32(16384)
	if h.ready != nil && h.ready.Limits.MaxTextureDimension2D > 0 {
		maxDim = h.ready.Limits.MaxTextureDimension2D
	}
	for _, op := range sources {
		imagedecode.RunTextureSource(h.sourceCtx, &h.sourceWG, frame.SurfaceID, frame.ViewID, frame.Generation, op, maxDim, loadImageBytes, h.submitDirect, h.emit)
	}
	if len(sources) > 0 && len(frame.Ops) == 0 && len(frame.Copies) == 0 && len(frame.Passes) == 0 && !frame.Present {
		completeGPUFrame(frame)
		return
	}
	h.submitDirect(frame)
}

func (h *headlessGPU) submitDirect(frame driver.GPUFrame) {
	h.mu.Lock()
	if h.ctrl != nil {
		h.ctrl.Submit(frame)
	}
	h.mu.Unlock()
	completeGPUFrame(frame)
}

// Wait blocks until any asynchronous texture-source decodes/uploads and pending GPU timestamp queries finish.
func (h *headlessGPU) Wait() {
	h.sourceWG.Wait()
	h.mu.Lock()
	if h.ctrl != nil {
		h.ctrl.FlushTimings()
	}
	h.mu.Unlock()
}

// Release lets every resource and the device go.
func (h *headlessGPU) Release() {
	if h.sourceCancel != nil {
		h.sourceCancel()
	}
	h.sourceWG.Wait()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.release()
}

func (h *headlessGPU) release() {
	if h.ctrl != nil {
		h.ctrl.Release()
		h.ctrl = nil
	}
	if h.g != nil {
		h.g.release()
		h.g = nil
	}
}
