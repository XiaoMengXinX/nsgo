// Package headless links the host's hardware GPU backend, which gpu.NewHardwareRenderer draws with, into a program that is not an NSGo app, such as a command-line renderer or an asset baker. Import it for its side effect:
//
//	import _ "github.com/nsgo-dev/nsgo/gpu/headless"
//
// It links Metal on macOS and iOS, Vulkan compute / OpenGL / Direct3D 11 on Windows, Vulkan compute / OpenGL through EGL on Linux, and Vulkan compute on Android, and nothing elsewhere, where NewHardwareRenderer returns gpu.ErrUnsupported. It starts no app runtime, locks no thread to main and leaves os.Args alone. NSGo apps and nsgotest link the backend already.
//
// Experimental: this package's API may change without a deprecation window
// alongside package gpu (see api-stability.yaml).
package headless
