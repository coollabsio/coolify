package models

import "app/internal/apiwrite"

// RunnerArchitecture maps uname -m to the label requested by a GitHub workflow.
func RunnerArchitecture(metadata *JSON) string {
	info, _ := metadata.Decode().(*apiwrite.Map)
	switch info.Get("arch") {
	case "x86_64":
		return "x64"
	case "aarch64":
		return "arm64"
	}
	return ""
}
