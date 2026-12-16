//go:build linux && !android && (amd64 || arm64)

package vkgpu

import (
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

var (
	vkLoadOnce sync.Once
	vkLibErr   error
	vkGetInst  uintptr
)

func loadVulkanLoader() (uintptr, error) {
	vkLoadOnce.Do(func() {
		var h uintptr
		var err error
		for _, name := range []string{"libvulkan.so.1", "libvulkan.so"} {
			h, err = purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_LOCAL)
			if err == nil && h != 0 {
				break
			}
		}
		if h == 0 {
			vkLibErr = fmt.Errorf("libvulkan.so.1 unavailable: %w", err)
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
