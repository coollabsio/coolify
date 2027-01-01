package dockerconf

import (
	"app/internal/compose/php"
	"app/internal/phpvalue"
	"app/models"
)

// DatabaseLabels is defaultDatabaseLabels(). kind is type(), for example standalone-redis.
func DatabaseLabels(uuid, name, project, environment, kind string) *php.Array {
	slug := php.Slug(name)
	return php.Strings("coolify.managed=true", "coolify.type=database", "coolify.databaseUuid="+uuid, "coolify.resourceName="+slug,
		"coolify.serviceName="+slug, "coolify.projectName="+php.Slug(project), "coolify.environmentName="+php.Slug(environment),
		"coolify.database.subType="+kind)
}

// VolumeMounts gives the mounts of local_persistent_volumes rows and the volumes key of the Compose file.
func VolumeMounts(volumes []*models.LocalPersistentVolume) (mounts []any, names *php.Array) {
	names = php.NewArray()
	for _, volume := range volumes {
		name, host := volume.Name, phpvalue.OrEmpty(volume.HostPath)
		if host != "" {
			mounts = append(mounts, host+":"+volume.MountPath)
		} else {
			mounts = append(mounts, name+":"+volume.MountPath)
		}
		if !php.Truthy(host) {
			names.Set(name, php.Map("name", name, "external", volume.IsExternal))
		}
	}
	return mounts, names
}

// ExternalNetwork is an entry of the networks key for a network that Coolify created.
func ExternalNetwork(name string) *php.Array {
	return php.Map("external", true, "name", name, "attachable", true)
}
