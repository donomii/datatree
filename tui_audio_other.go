//go:build !darwin

package main

import (
	"context"
	"fmt"
	"io"
)

func playTUINativeM4A(_ context.Context, _ io.Reader) error {
	return fmt.Errorf("terminal M4A playback is available on macOS")
}
