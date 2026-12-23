package deployment

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"app/internal/golden"
)

var (
	remoteCommit      = regexp.MustCompile(`\b([0-9a-fA-F]{40})[ ]*\t`)
	publicRepo        = regexp.MustCompile(`^https://[a-zA-Z0-9.-]+/[a-zA-Z0-9_./-]+$`)
	cacheImagePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._:/-]*$`)
)

func gitTransport(id string, probe, restricted bool) string {
	opts := "ssh -F /root/.ssh/coolify_git_" + id + ".config -o ConnectTimeout=30 -o ServerAliveInterval=15 -o ServerAliveCountMax=4"
	if probe {
		opts += " -p 22 -o Port=22"
	}
	opts += " -o LogLevel=ERROR"
	if restricted {
		opts += " -o IdentityFile=none -o IdentitiesOnly=yes"
	}
	return `GIT_SSH_COMMAND="` + opts + `" `
}

// Pull requests use the base branch for the initial clone. Repository
// content must not get credentials when checkout or LFS runs.
func (f helperInput) cloneCommand(commit string) string {
	a, d := f.Application, f.Deployment
	path := quote("/artifacts/" + d.UUID)
	ssh := gitTransport(d.UUID, false, false)
	clone := "git clone --depth=1"
	contentSSH, checkoutSSH := ssh, ""
	if d.PR != 0 {
		contentSSH = gitTransport(d.UUID, false, true)
		checkoutSSH = contentSSH
	} else {
		clone += " --recurse-submodules --shallow-submodules"
	}
	steps := []string{
		clone + " -b " + quote(a.Branch) + " -- " + quote(a.Repository) + " " + path,
		"cd " + path,
		"echo 'Fetching the commit.'",
		ssh + "git fetch --depth=1 origin " + quote(commit),
		checkoutSSH + "git -c advice.detachedHead=false checkout " + quote(commit) + " >/dev/null 2>&1",
	}
	if d.PR == 0 {
		steps = append(steps, "cd "+path,
			`if [ -f .gitmodules ]; then sed -i "s#[A-Za-z0-9._-]*@\(.*\):#https://\1/#g" `+path+"/.gitmodules || true",
			"echo 'Updating submodules.'", "git submodule sync", contentSSH+"git submodule update --init --recursive --depth=1; fi")
	}
	steps = append(steps, "cd "+path, "if git lfs ls-files -n | grep -q .; then echo 'Downloading Git LFS objects.'", contentSSH+"git lfs pull; fi")
	return strings.Join(steps, " && ")
}

// checkout models the default shallow public HTTPS checkout through Git
// metadata cleanup. Compose reads its input before removing .git itself.
func (f helperInput) checkout(t *golden.Transport, pins string) (string, error) {
	a, d := f.Application, f.Deployment
	base := strings.TrimSuffix(a.BaseDirectory, "/")
	if !identifier.MatchString(a.UUID) || !publicRepo.MatchString(a.Repository) || a.Branch == "" || strings.ContainsAny(a.Branch, "\r\n\x00") || d.PR < 0 ||
		!identifier.MatchString(f.Server.User) || (a.Settings.Builder && !identifier.MatchString(f.Builder.User)) ||
		(base != "" && !homePath.MatchString(base)) ||
		(a.Image != "" && !cacheImagePattern.MatchString(a.Image)) {
		return "", errors.New("unsupported checkout input")
	}
	server := f.Server
	if a.Settings.Builder {
		server = f.Builder
	}
	call := func(cmd string) golden.Reply {
		if server.User != "root" {
			cmd = "sudo " + cmd
		}
		return t.Call(golden.Call{Via: "batch", Host: server.Name, Script: cmd})
	}
	helper := func(cmd string) golden.Reply { return call("docker exec " + d.UUID + " bash -c " + quote(cmd)) }
	setup := func() error {
		cmd, err := gitSetup(t, d.UUID, pins)
		if err != nil {
			return err
		}
		if helper(cmd).ExitCode != 0 {
			return errors.New("Git configuration failed")
		}
		return nil
	}
	if a.Settings.Builder {
		if err := f.preDeploy(t, pins); err != nil {
			return "", err
		}
	} else if err := setup(); err != nil {
		return "", err
	}

	ref := "refs/heads/" + a.Branch
	if d.PR != 0 {
		ref = fmt.Sprintf("pull/%d/head", d.PR)
	}
	reply := helper(gitTransport(d.UUID, true, false) + "git ls-remote -- " + quote(a.Repository) + " " + quote(ref))
	readHosts := "cat /root/.ssh/coolify_git_" + d.UUID + ".known_hosts"
	helper(readHosts)
	match := remoteCommit.FindStringSubmatch(reply.Stdout)
	if reply.ExitCode != 0 || match == nil {
		return "", errors.New("cannot resolve branch head")
	}
	commit := match[1]
	// Build secrets require a fresh helper after resolving SOURCE_COMMIT.
	if err := f.startHelper(t); err != nil {
		return "", err
	}
	if err := setup(); err != nil {
		return "", err
	}
	checkCache := func() {
		image := a.UUID
		if a.Image != "" {
			image = a.Image
		}
		image += ":" + commit
		query := "docker images -q " + image + " 2>/dev/null"
		if strings.TrimSpace(call(query).Stdout) == "" && a.Image != "" {
			call("docker pull " + quote(image) + " 2>/dev/null")
			call(query)
		}
	}
	if a.Pack == "static" || a.Pack == "nixpacks" || a.Pack == "railpack" {
		checkCache()
	}
	if helper(f.cloneCommand(commit)).ExitCode != 0 {
		return "", errors.New("clone failed")
	}
	helper(readHosts)
	root := "/artifacts/" + d.UUID
	if d.PR != 0 && (f.Preview.Fork == nil || *f.Preview.Fork) {
		checked := helper("git -C " + quote(root) + " rev-parse HEAD")
		if checked.ExitCode != 0 || strings.TrimSpace(checked.Stdout) != commit || !a.Settings.Public || a.Settings.RequireApproval == nil || *a.Settings.RequireApproval {
			return "", errors.New("fork commit needs approval")
		}
	}
	if base != "" {
		// Check the closest existing parent before creating the work directory.
		probe := helper("root=$(realpath " + root + ") && dir=" + root + base + ` && while [ ! -e "$dir" ] && [ ! -L "$dir" ]; do dir=$(dirname "$dir"); done && real=$(realpath "$dir") && case "$real/" in "$root"/*) echo inside ;; *) echo outside ;; esac`)
		if probe.ExitCode != 0 || strings.TrimSpace(probe.Stdout) != "inside" {
			call("docker stop --time=30 " + quote(d.UUID))
			call(removeHelper(a.UUID + "-" + t.Now.Format("20060102T150405")))
			return "", errors.New("failed: Deployment failed. Removing the new version of your application.")
		}
	}
	f.makeDirectories(t)
	helper("cd " + root + " && git log -1 " + quote(commit) + " --pretty=%B")
	if d.PR == 0 {
		helper("test -f " + quote(root+"/coolify.json") + " && echo 'exists' || echo 'missing'")
		if a.Pack == "dockerfile" {
			checkCache()
		}
	}
	if a.Pack != "dockercompose" && !a.Settings.Preserve {
		helper("rm -fr " + root + "/.git")
	}
	return commit, nil
}
