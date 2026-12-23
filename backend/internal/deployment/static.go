package deployment

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"app/internal/golden"
)

// PlanStatic models a Git-backed static site with the default nginx image,
// default routing and a local Docker builder.
func PlanStatic(fixture map[string]any, pins string) golden.Transcript {
	return plan(fixture, func(f helperInput, t *golden.Transport) error {
		a := f.Application
		if a.Pack != "static" || a.Settings.Builder || f.Deployment.PR != 0 || len(a.Variables) > 0 || a.Image != "" {
			return errors.New("unsupported static deployment")
		}
		workers := 2
		if a.CPUs != "" {
			limit, err := strconv.ParseFloat(a.CPUs, 64)
			if err != nil || limit < 0 || math.IsNaN(limit) || limit > math.MaxInt32 {
				return errors.New("invalid static CPU limit")
			}
			// Each nginx worker reserves AIO events. Bound the worker count
			// by the container CPU quota instead of the host processor count.
			if limit > 0 {
				workers = int(math.Ceil(limit))
			}
		}
		commit, err := f.checkout(t, pins)
		if err != nil {
			return err
		}
		f.makeDirectories(t)
		if err := f.buildStatic(t, commit, workers); err != nil {
			return err
		}
		return f.afterBuild(t, commit)
	})
}

// simpleBuildEnv is the default build-time environment for a single domain
// without custom variables or a preview branch.
func (f helperInput) simpleBuildEnv() string {
	a := f.Application
	var lines []string
	if domain, err := url.Parse(a.Domains); err == nil && domain.Hostname() != "" {
		lines = append(lines, "COOLIFY_URL="+quote(a.Domains), "COOLIFY_FQDN="+quote(domain.Hostname()))
	}
	lines = append(lines, "COOLIFY_BRANCH="+quote(a.Branch), "COOLIFY_RESOURCE_UUID="+quote(a.UUID))
	return strings.Join(lines, "\n")
}

func (f helperInput) buildStatic(t *golden.Transport, commit string, workers int) error {
	root := f.workDir()
	prefix := "docker exec " + f.Deployment.UUID + " bash -c "
	if f.Server.User != "root" {
		prefix = "sudo " + prefix
	}
	run := func(command string) error {
		reply := t.Call(golden.Call{Via: "batch", Host: f.Server.Name, Script: prefix + quote(command)})
		if reply.ExitCode != 0 {
			return errors.New("static build failed")
		}
		return nil
	}
	write := func(path, contents string) error {
		cmd := writeEncoded(path, "")
		if strings.HasPrefix(path, root+"/") {
			cmd = "rm -f " + path + " && " + cmd
		}
		if err := run(cmd); err != nil {
			return err
		}
		t.WriteFile("helper", path, contents)
		return nil
	}
	if err := write("/artifacts/build-time.env", f.simpleBuildEnv()); err != nil {
		return err
	}
	if err := run("docker pull " + quote(staticImage)); err != nil {
		return err
	}
	if err := write(root+"/Dockerfile", fmt.Sprintf(staticDockerfile, staticImage, f.Deployment.UUID, workers)); err != nil {
		return err
	}
	if err := write(root+"/nginx.conf", staticNginx); err != nil {
		return err
	}
	build, progress := "docker build", ""
	if f.BuildKit {
		build, progress = "DOCKER_BUILDKIT=1 docker build", " --progress plain"
	}
	command := build + "  --network host -f " + root + "/Dockerfile" + progress + " -t " + f.Application.UUID + ":" + commit + " " + root
	if err := write("/artifacts/build.sh", command); err != nil {
		return err
	}
	if err := run("cat /artifacts/build.sh"); err != nil {
		return err
	}
	return run("bash /artifacts/build.sh")
}

const staticImage = "nginx:alpine"

// Preserve the Dockerfile layout produced by build_static_image.
const staticDockerfile = `FROM %s
        WORKDIR /usr/share/nginx/html/
        LABEL coolify.deploymentId=%s
        COPY . .
        RUN rm -f /usr/share/nginx/html/nginx.conf
        RUN rm -f /usr/share/nginx/html/Dockerfile
        RUN rm -f /usr/share/nginx/html/docker-compose.yaml
        RUN rm -f /usr/share/nginx/html/.env
        COPY ./nginx.conf /etc/nginx/conf.d/default.conf
RUN sed -i 's/^worker_processes.*/worker_processes %d;/' /etc/nginx/nginx.conf`

// defaultNginxConfiguration in bootstrap/helpers/shared.php.
const staticNginx = `server {
    absolute_redirect off;

    location / {
        root /usr/share/nginx/html;
        index index.html index.htm;
        try_files $uri $uri.html $uri/ =404;
    }

    # Handle 404 errors
    error_page 404 /404.html;
    location = /404.html {
        root /usr/share/nginx/html;
        internal;
    }

    # Handle server errors (50x)
    error_page 500 502 503 504 /50x.html;
    location = /50x.html {
        root /usr/share/nginx/html;
        internal;
    }
}`
