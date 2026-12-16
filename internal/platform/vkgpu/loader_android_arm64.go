//go:build android && arm64

package vkgpu

import (
	"fmt"
	"sync"

	"github.com/nsgo-dev/nsgo/internal/purego"
)

var (
	vkLoadOnce sync.Once
	vkLibErr   error
	vkGetInst  uintptr
)

func loadVulkanLoader() (uintptr, error) {
	vkLoadOnce.Do(func() {
		h, err := purego.Dlopen("libvulkan.so", purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil || h == 0 {
			vkLibErr = fmt.Errorf("libvulkan.so unavailable: %w", err)
			return
		}
		addr, err := purego.Dlsym(h, "vkGetInstanceProcAddr")
		if err != nil || addr == 0 {
			vkLibErr = fmt.Errorf("vkGetInstanceProcAddr missing: %w", err)
			return
		}
		vkGetInst = addr
	})
	return vkGetInst, vkLibErr
}

//go:uintptrescapes
func vkCall(fn uintptr, args ...uintptr) uintptr {
	r, _, _ := purego.SyscallN(fn, args...)
	return r
}
