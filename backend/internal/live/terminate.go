package live

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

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

// CanInspectWorker fails when this user cannot read the environment of the worker process and its commands. Only the user of
// the worker can: root in a container has no permission for processes of another user. Without a worker there is no error.
func CanInspectWorker() error {
	pid, err := workerPID("/proc")
	if err != nil {
		return nil
	}
	file, err := os.Open(fmt.Sprintf("/proc/%d/environ", pid))
	if errors.Is(err, os.ErrPermission) {
		return errors.New("this user cannot read the processes of the worker")
	}
	if err == nil {
		file.Close()
	}
	return nil
}

// workerPID finds the process "coolify worker". With an option, the command does another task, for example "-import".
//
// It reads only the command line. Root in a container cannot read the exe link of a worker that runs as www-data.
func workerPID(proc string) (int, error) {
	files, _ := filepath.Glob(filepath.Join(proc, "[0-9]*", "cmdline"))
	for _, file := range files {
		line, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		// Each argument ends with a zero byte.
		arguments := strings.Split(string(line), "\x00")
		if len(arguments) == 3 && filepath.Base(arguments[0]) == "coolify" && arguments[1] == "worker" && arguments[2] == "" {
			return strconv.Atoi(filepath.Base(filepath.Dir(file)))
		}
	}
	return 0, errors.New("the Go worker is off or starts now, or this is not the Coolify container")
}
