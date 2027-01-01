package deploy

import (
	"math"
	"strings"

	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/phpvalue"
	"app/internal/remote"
)

const nginxImage = "nginx:alpine" // The only case of StaticImageTypes.

// staticImage stops the deployment for an image that older versions accepted through the API.
func (d *deployment) staticImage() string {
	image := d.application.Text("static_image")
	if image != nginxImage {
		throw(failure("The static image '%s' is not supported. Select a supported web server (%s) in the application settings and deploy again.", image, nginxImage))
	}
	return image
}

// pullLatestImage is pull_latest_image().
func (d *deployment) pullLatestImage(image string) {
	d.line("%s", "Pulling latest image ("+image+") from the registry.")
	d.run(command{text: d.inHelper("docker pull " + remote.Quote(image)), hidden: true})
}

// nginxWorkersStep is staticNginxWorkerProcessesStep(). The stock nginx.conf starts one worker for each CPU of the host,
// and each worker reserves Linux AIO events, so many static sites on a large host use up fs.aio-max-nr.
func (d *deployment) nginxWorkersStep() string {
	workers := 2
	if limit := php.Float(d.application.Get("limits_cpus")); limit > 0 {
		workers = int(math.Ceil(limit))
	}
	return "RUN sed -i 's/^worker_processes.*/worker_processes " + php.String(workers) + ";/' /etc/nginx/nginx.conf"
}

func (d *deployment) nginxConfiguration() string {
	if custom := application.CustomNginxConfiguration(d.applicationModel()); custom != "" {
		return custom
	}
	return application.NginxConfiguration(d.setting.IsSpa)
}

// buildStaticImage is build_static_image().
func (d *deployment) buildStaticImage() {
	d.line("----------------------------------------")
	d.line("Static deployment. Copying static assets to the image.")
	if php.Truthy(d.application.Text("static_image")) {
		d.pullLatestImage(d.staticImage())
	}
	d.run(d.staticSiteBuild()...)
	d.line("Building docker image completed.")
}

// staticSiteBuild copies the repository into a web server image.
func (d *deployment) staticSiteBuild() []command {
	const indent = "\n        "
	dockerfile := "FROM " + d.staticImage() + indent + strings.Join([]string{
		"WORKDIR /usr/share/nginx/html/",
		"LABEL coolify.deploymentId=" + d.uuid,
		"COPY . .",
		"RUN rm -f /usr/share/nginx/html/nginx.conf",
		"RUN rm -f /usr/share/nginx/html/Dockerfile",
		"RUN rm -f /usr/share/nginx/html/docker-compose.yaml",
		"RUN rm -f /usr/share/nginx/html/.env",
		"COPY ./nginx.conf /etc/nginx/conf.d/default.conf",
	}, indent) + "\n" + d.nginxWorkersStep()
	return append(d.nginxFiles(dockerfile), d.buildScript(d.plainStaticBuild())...)
}

// staticFilesBuild copies the files that the build image made into a web server image.
func (d *deployment) staticFilesBuild(args string) []command {
	script, progress := "docker build ", ""
	if d.buildkit {
		script, progress = "DOCKER_BUILDKIT=1 docker build ", " --progress plain"
	}
	script = d.withBuildtimeEnvironment(script + d.addHosts + " --network host -f " + d.workdir + "/Dockerfile " + args + progress + " -t " + d.productionImageName + " " + d.workdir)
	return append(d.nginxFiles(d.builtFilesDockerfile()), d.buildScript(script)...)
}

// buildRailpackStaticImage is build_railpack_static_image().
func (d *deployment) buildRailpackStaticImage() {
	d.run(append(d.nginxFiles(d.builtFilesDockerfile()), d.buildScript(d.plainStaticBuild())...)...)
}

func (d *deployment) builtFilesDockerfile() string {
	directory := strings.Trim(d.application.Text("publish_directory"), "/")
	if php.Truthy(directory) {
		directory = "/" + directory
	} else {
		directory = ""
	}
	return "FROM " + d.staticImage() + "\nWORKDIR /usr/share/nginx/html/\nLABEL coolify.deploymentId=" + d.uuid +
		"\nCOPY --from=" + d.buildImageName + " /app" + directory + " .\nCOPY ./nginx.conf /etc/nginx/conf.d/default.conf\n" + d.nginxWorkersStep()
}

func (d *deployment) plainStaticBuild() string {
	text := "docker build " + d.addHosts + " --network host -f " + d.workdir + "/Dockerfile"
	if d.buildkit {
		text = "DOCKER_BUILDKIT=1 " + text + " --progress plain"
	}
	return text + " -t " + d.productionImageName + " " + d.workdir
}

// nginxFiles writes the two files of a web server image. The repository can have links at these names, so the old files
// go away first.
func (d *deployment) nginxFiles(dockerfile string) []command {
	write := func(path, content string) command {
		return command{text: d.inHelper("rm -f " + path + " && echo '" + phpvalue.Base64(content) + "' | base64 -d | tee " + path + " > /dev/null")}
	}
	return []command{write(d.workdir+"/Dockerfile", dockerfile), write(d.workdir+"/nginx.conf", d.nginxConfiguration())}
}
