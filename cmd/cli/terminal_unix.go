//go:build unix

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// terminalDevice is the controlling terminal, which the password prompt reads.
const terminalDevice = "/dev/tty"

// terminalOutputDevice is the device the password prompt writes to: the same
// controlling terminal, so one handle serves both.
const terminalOutputDevice = terminalDevice

// terminalInfo reports whether f is a terminal and, if so, its width in
// columns (0 when unknown). The window-size ioctl fails on pipes, files and
// /dev/null, so none of them count as a terminal.
func terminalInfo(f *os.File) (bool, int) {
	ws, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return false, 0
	}
	return true, int(ws.Col)
}
