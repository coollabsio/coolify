package live

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

const program = "coolify-go-worker"

// Terminate is horizon:terminate for the worker of this container. The container starts it again. It needs no settings.
func Terminate() error {
	pid, err := workerPID("/proc")
	if err != nil {
		return err
	}
	if err := syscall.Kill(pid, syscall.SIGUSR1); err != nil {
		return errors.New("cannot signal the Go worker")
	}
	fmt.Println("The Go worker takes no new job. It restarts when its running jobs have ended.")
	return nil
}

// workerPID finds the worker by its program. With an argument, the program does another task, for example "-hand-back".
func workerPID(proc string) (int, error) {
	links, _ := filepath.Glob(filepath.Join(proc, "[0-9]*", "exe"))
	for _, link := range links {
		if target, err := os.Readlink(link); err != nil || filepath.Base(target) != program {
			continue
		}
		directory := filepath.Dir(link)
		// Each argument ends with a zero byte.
		if line, err := os.ReadFile(filepath.Join(directory, "cmdline")); err != nil || len(line) == 0 || bytes.IndexByte(line, 0) != len(line)-1 {
			continue
		}
		return strconv.Atoi(filepath.Base(directory))
	}
	return 0, errors.New("the Go worker is off or starts now, or this is not the Coolify container")
}
