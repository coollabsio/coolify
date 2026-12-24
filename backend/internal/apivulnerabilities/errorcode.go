package apivulnerabilities

import "app/internal/apiwrite"

// ErrorMessage is ImageScanErrorCode::message(). It never holds the output of a command.
func ErrorMessage(code string, context *apiwrite.Map) string {
	text := func(key, missing string) string {
		if value := context.Get(key); value != nil {
			return apiwrite.String(value)
		}
		return missing
	}
	server, n := text("server", "the server"), text("n", "?")
	page := " on the Vulnerabilities page of " + server + "."
	switch code {
	case "disk_space":
		if context.Get("n") != nil {
			return "Not enough disk space on " + server + ": " + n + " GB needed."
		}
		return "Not enough disk space on " + server + "."
	case "db_too_old":
		return "The vulnerability database is " + n + " days old. " + server + " cannot reach grype.anchore.io."
	case "db_missing":
		return "The vulnerability database is not on " + server + " yet. Wait for the first update to finish or check that " + server + " can reach grype.anchore.io."
	case "timeout":
		switch text("step", "") {
		case "db-status":
			return "The check of the vulnerability database took too long and was stopped. Grype reads the whole database file, which is slow on a slow disk. Raise the Grype time limit" + page
		case "save":
			return "Docker took too long to export the image and was stopped. Raise the Syft time limit" + page
		case "sbom":
			return "Syft took too long and was stopped. Raise the Syft time limit" + page
		case "grype":
			return "Grype took too long and was stopped. Raise the Grype time limit" + page
		}
		return "The scan took too long and was stopped."
	case "out_of_memory":
		return "The scanner ran out of memory and was stopped. Raise the scanner memory limit on the Vulnerabilities page of " + server + ", and make sure that " + server + " has that much free memory."
	case "lock_busy":
		return "Another scan is still running on " + server + "."
	case "registry_auth":
		return "Coolify cannot read this image from its registry. Log in to the registry on " + server + "."
	case "build_server_off":
		return "Image scanning is off on the build server."
	case "scanning_off":
		return "Turn on image scanning on " + server + "."
	case "custom_command":
		return "Coolify cannot check the image because this application uses a custom build or start command."
	case "image_missing":
		return "The image is not on " + server + ". Click Scan now to pull and scan it. An image that Coolify builds needs a new deploy."
	case "pull_failed":
		return "Coolify could not pull the image to " + server + ". Check the image name, and log in to its registry on " + server + " if it is private."
	case "truncated":
		return "The scan result was too large to read completely."
	case "no_package_database":
		return "Coolify found no package database of a supported package manager (dpkg, rpm, apk, pacman) on " + server + "."
	}
	return "The scan could not run."
}
