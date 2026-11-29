//go:build !darwin && !linux

package main

import (
	"os/exec"
)

type termState struct {
	saved string
	fd    int
}

func makeTerminalRaw(fd int) (*termState, error) {
	out, err := exec.Command("stty", "-g").Output()
	if err != nil {
		return nil, err
	} else {
		saved := string(out)
		setErr := exec.Command("stty", "raw", "-echo", "cbreak").Run()
		if setErr != nil {
			return nil, setErr
		} else {
			return &termState{saved: saved, fd: fd}, nil
		}
	}
}

func restoreTerminalState(state *termState) error {
	if state == nil || state.saved == "" {
		return nil
	} else {
		return exec.Command("stty", state.saved).Run()
	}
}

func getTerminalSize(fd int) (int, int, error) {
	return 80, 24, nil
}
