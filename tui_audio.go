package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"datahumper/drivers_go/driverlib"
)

func toggleTUIAudio(state *TUIState, events chan<- TUIEvent) {
	node := getSelectedNode(state)
	switch {
	case state.audioCancel != nil:
		state.audioCancel()
		state.statusMessage = "Stopping audio..."
	case node == nil || state.store == nil || node.Handle.Hid == "":
		state.statusMessage = "Select a readable audio file to play"
	default:
		ctx, cancel := context.WithCancel(context.Background())
		state.audioCancel = cancel
		stopped := make(chan struct{})
		state.audioStopped = stopped
		state.statusMessage = "Playing " + node.Name + " (P: stop)"
		go runTUIAudio(ctx, state.store, *node, stopped, events)
	}
	state.statusTime = time.Now()
}

func runTUIAudio(ctx context.Context, store *Store, node TUINode, stopped chan<- struct{}, events chan<- TUIEvent) {
	result := TUIEvent{Type: "audio_done", PreviewText: "Finished playing " + node.Name}
	defer func() {
		switch failure := recover(); {
		case ctx.Err() != nil:
			result.PreviewText = "Stopped audio: " + node.Name
		case failure != nil:
			result.PreviewText = fmt.Sprintf("Cannot play %s: %v", node.Name, failure)
		}
		close(stopped)
		events <- result
	}()
	if err := playTUIAudio(ctx, store, node); err != nil {
		result.PreviewText = fmt.Sprintf("Cannot play %s: %v", node.Name, err)
	}
}

func playTUIAudio(ctx context.Context, store *Store, node TUINode) error {
	path, local := resolveLocalFilePath(store, node.Handle)
	var data []byte
	var err error
	if local {
		data, err = readFileCancellable(ctx, path, maxPreviewTextBytes)
	} else {
		data, err = store.serveChildRange(node.Handle, 0, -1)
	}
	mime := driverlib.AudioMIME(data)
	ext := map[string]string{"audio/wav": ".wav", "audio/mpeg": ".mp3", "audio/flac": ".flac", "audio/ogg": ".ogg", "audio/mp4": ".m4a"}[mime]
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return fmt.Errorf("reading audio bytes: %w", err)
	case ext == "":
		return fmt.Errorf("expected a recognized audio header")
	case !local:
		file, err := os.CreateTemp("", "datatree-audio-*"+ext)
		if err != nil {
			return fmt.Errorf("creating audio file: %w", err)
		}
		path = file.Name()
		defer os.Remove(path)
		_, writeErr := file.Write(data)
		closeErr := file.Close()
		switch {
		case writeErr != nil:
			return fmt.Errorf("writing audio file: %w", writeErr)
		case closeErr != nil:
			return fmt.Errorf("closing audio file: %w", closeErr)
		}
	}
	var player *exec.Cmd
	if native, err := exec.LookPath("/usr/bin/afplay"); err == nil && mime != "audio/ogg" {
		player = exec.CommandContext(ctx, native, path)
	} else if ffplay, err := exec.LookPath("ffplay"); err == nil {
		player = exec.CommandContext(ctx, ffplay, "-loglevel", "error", "-nodisp", "-autoexit", "-protocol_whitelist", "file", "-i", path)
	} else {
		return fmt.Errorf("no player for %s; install FFmpeg with ffplay", mime)
	}
	if output, err := player.CombinedOutput(); err != nil {
		return fmt.Errorf("%s failed: %w %s", player.Path, err, strings.TrimSpace(string(output)))
	}
	return nil
}
