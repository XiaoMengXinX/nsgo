### Added

- Add pure-Go headless Vulkan 1.2 compute and `VK_KHR_acceleration_structure` / `VK_KHR_ray_query` backend (`gpu.APIVulkan`, `Features.RayQuery`, `Features.RayQueryHardware`) on Windows, Linux, and Android via dynamic loader with zero cgo and safe fallback to OpenGL / Direct3D 11 / software (#4695, #4803).
