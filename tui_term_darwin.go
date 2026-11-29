//go:build darwin

package main

import (
	"golang.org/x/sys/unix"
)

type termState struct {
	termios *unix.Termios
	fd      int
}

func makeTerminalRaw(fd int) (*termState, error) {
	old, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		return nil, err
	} else {
		raw := *old
		raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
		raw.Oflag &^= unix.OPOST
		raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
		raw.Cflag &^= unix.CSIZE | unix.PARENB
		raw.Cflag |= unix.CS8
		raw.Cc[unix.VMIN] = 1
		raw.Cc[unix.VTIME] = 0

		setErr := unix.IoctlSetTermios(fd, unix.TIOCSETA, &raw)
		if setErr != nil {
			return nil, setErr
		} else {
			return &termState{termios: old, fd: fd}, nil
		}
	}
}

func restoreTerminalState(state *termState) error {
	if state == nil || state.termios == nil {
		return nil
	} else {
		return unix.IoctlSetTermios(state.fd, unix.TIOCSETA, state.termios)
	}
}

func getTerminalSize(fd int) (int, int, error) {
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil {
		return 80, 24, err
	} else {
		width := int(ws.Col)
		height := int(ws.Row)
		if width <= 0 {
			width = 80
		} else {
			// keep measured width
		}
		if height <= 0 {
			height = 24
		} else {
			// keep measured height
		}
		return width, height, nil
	}
}
