package live

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const service = "/run/service/coolify-go-worker"

// Terminate is horizon:terminate for the worker that s6 runs in this container. s6 starts it again. It needs no settings.
func Terminate() error {
	out, err := exec.Command("/command/s6-svstat", "-o", "pid", service).Output()
	if err != nil {
		return errors.New("cannot find the Go worker; run this command in the Coolify container")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pid <= 0 {
		return errors.New("the Go worker does not run")
	}
	// The service is a shell, PHP or "sleep" while the worker is off or starts.
	if program, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe"); err != nil || filepath.Base(program) != filepath.Base(service) {
		return errors.New("the Go worker is off or starts now")
	}
	if err := syscall.Kill(pid, syscall.SIGUSR1); err != nil {
		return errors.New("cannot signal the Go worker")
	}
	fmt.Println("The Go worker takes no new job. It restarts when its running jobs have ended.")
	return nil
}
