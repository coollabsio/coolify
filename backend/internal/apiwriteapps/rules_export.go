package apiwriteapps

// ValidHealthCheckHost is ValidationPatterns::isValidHealthCheckHost().
func ValidHealthCheckHost(value any) bool { return healthCheckHost(nil, "", value) == nil }

// ValidGPUOptions tells whether ApplicationSetting::parseGpuOptions() can read the text.
func ValidGPUOptions(value any) bool { return gpuOptions(nil, "", value) == nil }

// ExposedPort is get_port_from_dockerfile(), or "80" for a Dockerfile without EXPOSE.
func ExposedPort(dockerfile string) string { return exposedPort(dockerfile) }
