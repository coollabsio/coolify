package deployment

import (
	"fmt"
	"strconv"
	"strings"
)

// TRAEFIK_GZIP_EXCLUDED_CONTENT_TYPES in bootstrap/helpers/constants.php.
const skipGzip = "text/event-stream," +
	"video/mp4,video/webm,video/ogg,video/quicktime,video/x-matroska,video/x-msvideo,video/mpeg,video/mp2t,video/3gpp,video/x-m4v,video/x-flv," +
	"audio/mpeg,audio/mp4,audio/aac,audio/ogg,audio/opus,audio/webm,audio/wav,audio/x-wav,audio/flac,audio/x-m4a," +
	"image/jpeg,image/png,image/gif,image/webp,image/avif," +
	"application/pdf,application/octet-stream,application/zip,application/gzip,application/x-gzip,application/zstd,application/x-7z-compressed,application/x-rar-compressed,application/x-bzip2,application/x-xz,application/x-tar"

func (f helperInput) imageLabels() []string {
	a := f.Application
	labels := f.proxyLabels()
	slug := func(name string) string { return strings.ReplaceAll(strings.ToLower(name), " ", "-") }
	return append(labels,
		"coolify.managed=true",
		"coolify.version="+f.Versions.Coolify,
		"coolify.applicationUuid="+a.UUID,
		"coolify.type=application",
		"coolify.name="+a.UUID,
		"coolify.resourceName="+slug(a.Name),
		"coolify.projectName="+slug(f.Project.Name),
		"coolify.serviceName="+slug(a.Name),
		"coolify.environmentName="+slug(f.Project.Environment),
		"coolify.pullRequestId="+strconv.Itoa(f.Deployment.PR),
	)
}

// Preserve Symfony's mapping order and scalar quoting in the uploaded YAML.
func (f helperInput) imageCompose(container string) string {
	a := f.Application
	memory := a.Memory
	if memory == "" || memory == "0" {
		memory = "'0'"
	}
	cpus := a.CPUs
	if cpus == "" {
		cpus = "0.0"
	}
	var out strings.Builder
	fmt.Fprintf(&out, `services:
    %s:
        image: '%s:%s'
        container_name: %s
        restart: unless-stopped
        expose:
            - '%s'
        networks:
            coolify:
                aliases:
                    - %s
        mem_limit: %s
        memswap_limit: '0'
        mem_swappiness: 60
        mem_reservation: '0'
        cpus: %s
        cpu_shares: 1024
        env_file:
            - .env
%s        labels:
`, container, a.Image, a.Tag, container, a.Port, container, memory, cpus, f.rollingHealthCheck())
	for _, label := range f.imageLabels() {
		if strings.ContainsAny(label, " ,:*{}") {
			label = "'" + label + "'"
		}
		fmt.Fprintf(&out, "            - %s\n", label)
	}
	if a.Mapping != "" {
		fmt.Fprintf(&out, `        ports:
            - '%s'
`, a.Mapping)
	}
	if f.Deployment.PR != 0 {
		out.WriteString(f.previewVolumes())
	}
	out.WriteString(`networks:
    coolify:
        external: true
        name: coolify
        attachable: true
`)
	return out.String()
}
