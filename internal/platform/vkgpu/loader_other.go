//go:build !((windows && (amd64 || arm64)) || (linux && !android && (amd64 || arm64)) || (android && arm64))

package vkgpu

import "errors"

var errVulkanUnsupportedTarget = errors.New("headless Vulkan is not supported on this target")

func loadVulkanLoader() (uintptr, error) {
	return 0, errVulkanUnsupportedTarget
}

func vkCall(fn uintptr, args ...uintptr) uintptr {
	return 0
}
