package storages

import "app/internal/dockerconf"

// hostFilePath is validateHostFileMountPath().
func hostFilePath(input, context string) (string, error) {
	return dockerconf.HostFilePath(input, context)
}
