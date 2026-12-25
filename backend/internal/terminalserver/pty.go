package terminalserver

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// startPTY runs a command as the leader of a new session in a new pseudo-terminal.
func startPTY(command *exec.Cmd, cols, rows uint16) (terminal *os.File, err error) {
	terminal, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			terminal.Close()
		}
	}()
	var number int
	err = control(terminal, func(fd int) (err error) {
		if err = unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
			return err
		}
		number, err = unix.IoctlGetInt(fd, unix.TIOCGPTN)
		return err
	})
	if err != nil {
		return nil, err
	}
	child, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	defer child.Close()
	err = control(child, func(fd int) error {
		// ssh gives these modes to the server. They are the modes of node-pty.
		modes, err := unix.IoctlGetTermios(fd, unix.TCGETS)
		if err != nil {
			return err
		}
		modes.Iflag |= unix.IUTF8 | unix.IXANY | unix.IMAXBEL | unix.BRKINT
		return unix.IoctlSetTermios(fd, unix.TCSETS, modes)
	})
	if err != nil {
		return nil, err
	}
	if err = resize(terminal, cols, rows); err != nil {
		return nil, err
	}
	command.Stdin, command.Stdout, command.Stderr = child, child, child
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	return terminal, command.Start()
}

func resize(terminal *os.File, cols, rows uint16) error {
	return control(terminal, func(fd int) error {
		return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Col: cols, Row: rows})
	})
}

// control keeps the file in the non-blocking mode, which File.Fd would end. The deadlines need that mode.
func control(file *os.File, call func(fd int) error) error {
	raw, err := file.SyscallConn()
	if err != nil {
		return err
	}
	var failed error
	if err := raw.Control(func(fd uintptr) { failed = call(int(fd)) }); err != nil {
		return err
	}
	return failed
}
