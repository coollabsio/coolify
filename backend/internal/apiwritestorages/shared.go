package apiwritestorages

// MountPath is validateFileMountPath().
func MountPath(input, context string) (string, error) { return mountPath(input, context) }

// HostPath is LocalFileVolume::resolveHostPath().
func HostPath(directory, input, context string) (string, error) {
	return hostPath(directory, input, context)
}
