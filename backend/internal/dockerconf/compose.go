package dockerconf

import (
	"app/internal/apiwrite"
	"app/internal/compose/php"
)

// DatabaseLabels is defaultDatabaseLabels(). kind is type(), for example standalone-redis.
func DatabaseLabels(uuid, name, project, environment, kind string) *php.Array {
	slug := php.Slug(name)
	return php.Strings("coolify.managed=true", "coolify.type=database", "coolify.databaseUuid="+uuid, "coolify.resourceName="+slug,
		"coolify.serviceName="+slug, "coolify.projectName="+php.Slug(project), "coolify.environmentName="+php.Slug(environment),
		"coolify.database.subType="+kind)
}

// VolumeMounts gives the mounts of local_persistent_volumes rows and the volumes key of the Compose file.
func VolumeMounts(volumes []*apiwrite.Record) (mounts []any, names *php.Array) {
	names = php.NewArray()
	for _, volume := range volumes {
		name, host := volume.Text("name"), volume.Text("host_path")
		if host != "" {
			mounts = append(mounts, host+":"+volume.Text("mount_path"))
		} else {
			mounts = append(mounts, name+":"+volume.Text("mount_path"))
		}
		if !php.Truthy(host) {
			names.Set(name, php.Map("name", name, "external", apiwrite.Bool(volume.Raw("is_external"))))
		}
	}
	return mounts, names
}

// ExternalNetwork is an entry of the networks key for a network that Coolify created.
func ExternalNetwork(name string) *php.Array {
	return php.Map("external", true, "name", name, "attachable", true)
}
