//go:build android

package android

import (
	"errors"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/vkgpu"
)

// init gives gpu.HardwareRenderer the Android headless Vulkan compute device.
// Only a renderer calls headlessHost's method, so a program without one links none of it.
func init() { driver.GPUHeadlessHost = headlessHost{} }

type headlessHost struct{}

func (headlessHost) NewGPUHeadless(cfg driver.GPUViewConfig, width, height int, emit func(*driver.GPUEvent)) (driver.GPUHeadless, error) {
	if cfg.DepthFormat != driver.GPUFormatUndefined {
		return nil, errors.New("Android headless Vulkan supports compute-only sessions (FormatUndefined)")
	}
	return vkgpu.NewHeadless(cfg, width, height, emit)
}
