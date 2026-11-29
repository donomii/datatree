package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"datahumper/drivers_go/driverlib"
	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/flac"
	"github.com/gopxl/beep/v2/mp3"
	"github.com/gopxl/beep/v2/speaker"
	"github.com/gopxl/beep/v2/vorbis"
	"github.com/gopxl/beep/v2/wav"
)

const (
	tuiAudioPlayKind = "audio-action-play"
	tuiAudioStopKind = "audio-action-stop"
)

func isTUIAudioAction(node *TUINode) bool {
	return node != nil && (node.Kind == tuiAudioPlayKind || node.Kind == tuiAudioStopKind)
}

func buildTUIChildren(node *TUINode, resources []Resource) []*TUINode {
	children := buildTUINodesFromResources(resources, node.ID)
	if node.Kind != "audio" || node.Handle.Hid == "" {
		return children
	}
	return append([]*TUINode{
		{ID: "\x00" + tuiAudioPlayKind + ":" + node.ID, ParentID: node.ID, Name: "Play", Kind: tuiAudioPlayKind, Size: -1, IsLeaf: true},
		{ID: "\x00" + tuiAudioStopKind + ":" + node.ID, ParentID: node.ID, Name: "Stop", Kind: tuiAudioStopKind, Size: -1, IsLeaf: true},
	}, children...)
}

func activateTUIAudioAction(state *TUIState, action *TUINode, events chan<- TUIEvent) {
	node := findNodeByID(state.rootNodes, action.ParentID)
	switch {
	case node == nil:
		return
	case action.Kind == tuiAudioPlayKind:
		startTUIAudio(state, node, events)
	case state.audioNodeID == node.ID:
		stopTUIAudio(state)
	case state.audioNext != nil && state.audioNext.ID == node.ID:
		state.audioNext = nil
		state.statusMessage = "Cancelled playback of " + node.Name
	default:
		state.statusMessage = "Not playing " + node.Name
	}
	state.statusTime = time.Now()
}

func stopTUIAudio(state *TUIState) {
	state.audioNext = nil
	if state.audioCancel != nil {
		state.audioCancel()
		state.statusMessage = "Stopping audio..."
	}
	state.statusTime = time.Now()
}

func toggleTUIAudio(state *TUIState, node *TUINode, events chan<- TUIEvent) {
	if state.audioCancel != nil {
		stopTUIAudio(state)
	} else {
		startTUIAudio(state, node, events)
	}
}

func startTUIAudio(state *TUIState, node *TUINode, events chan<- TUIEvent) {
	switch {
	case node == nil || state.store == nil || node.Handle.Hid == "":
		state.statusMessage = "Select a readable audio file to play"
	case state.audioCancel != nil && state.audioNodeID == node.ID:
		state.statusMessage = "Already playing " + node.Name
	case state.audioCancel != nil:
		next := *node
		state.audioNext = &next
		state.audioCancel()
		state.statusMessage = "Switching to " + node.Name
	default:
		ctx, cancel := context.WithCancel(context.Background())
		state.audioCancel = cancel
		state.audioNodeID = node.ID
		stopped := make(chan struct{})
		state.audioStopped = stopped
		state.statusMessage = "Playing " + node.Name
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
	if fallback, err := playTUIAudio(ctx, store, node); err != nil {
		result.PreviewText = fmt.Sprintf("Cannot play %s: %v", node.Name, err)
	} else if fallback {
		result.PreviewText = "Opened " + node.Name + " in external player"
	}
}

func playTUIAudio(ctx context.Context, store *Store, node TUINode) (bool, error) {
	path, local := resolveLocalFilePath(store, node.Handle)
	var source io.ReadSeeker
	if local {
		file, err := os.Open(path)
		if err != nil {
			return false, fmt.Errorf("opening audio: %w", err)
		}
		defer file.Close()
		source = file
	} else {
		data, err := store.serveChildRange(node.Handle, 0, -1)
		if err != nil {
			return false, fmt.Errorf("reading audio bytes: %w", err)
		}
		source = bytes.NewReader(data)
	}
	header, err := io.ReadAll(io.LimitReader(source, maxPreviewTextBytes))
	if err != nil {
		return false, fmt.Errorf("reading audio header: %w", err)
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return false, fmt.Errorf("rewinding audio: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	mime := driverlib.AudioMIME(header)
	return playRecognizedTUIAudio(ctx, mime, func() error {
		return playTUIAudioInProcess(ctx, source, header, mime)
	}, func() error {
		return openTUIAudioFallback(ctx, path, source, mime)
	})
}

func playRecognizedTUIAudio(ctx context.Context, mime string, play func() error, fallback func() error) (bool, error) {
	switch {
	case ctx.Err() != nil:
		return false, ctx.Err()
	case mime == "":
		return false, fmt.Errorf("expected a recognized audio header")
	}
	builtInErr := play()
	switch {
	case ctx.Err() != nil:
		return false, ctx.Err()
	case builtInErr == nil:
		return false, nil
	}
	if err := fallback(); err != nil {
		return false, fmt.Errorf("built-in player: %v; external player: %w", builtInErr, err)
	}
	return true, nil
}

func openTUIAudioFallback(ctx context.Context, path string, source io.ReadSeeker, mime string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	extensions := map[string][]string{
		"audio/wav": {".wav", ".wave"}, "audio/mpeg": {".mp3"},
		"audio/flac": {".flac"}, "audio/ogg": {".ogg", ".oga", ".opus"},
		"audio/mp4": {".m4a"},
	}[mime]
	if len(extensions) == 0 {
		return fmt.Errorf("no external audio file type for %s", mime)
	}
	for _, ext := range extensions {
		if strings.EqualFold(filepath.Ext(path), ext) {
			_, err := launchExternalViewerPath(path)
			return err
		}
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewinding audio for external player: %w", err)
	}
	data, err := io.ReadAll(source)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return fmt.Errorf("reading audio for external player: %w", err)
	default:
		_, err := launchExternalViewer("audio"+extensions[0], "audio", data)
		return err
	}
}

func playTUIAudioInProcess(ctx context.Context, source io.ReadSeeker, header []byte, mime string) error {
	switch {
	case mime == "audio/mp4":
		return playTUINativeM4A(ctx, source)
	case mime == "audio/ogg" && len(header) >= 28 && bytes.HasPrefix(header[min(len(header), 27+int(header[26])):], []byte("OpusHead")):
		stream, err := decodeTUIOpus(source)
		if err != nil {
			return fmt.Errorf("decoding Opus: %w", err)
		}
		return playTUIStream(ctx, stream, tuiAudioRate)
	default:
		stream, format, err := decodeTUIAudio(struct{ io.ReadSeeker }{source}, mime)
		if err != nil {
			return fmt.Errorf("decoding audio: %w", err)
		}
		defer stream.Close()
		return playTUIStream(ctx, stream, format.SampleRate)
	}
}

func decodeTUIAudio(source io.Reader, mime string) (beep.StreamCloser, beep.Format, error) {
	switch mime {
	case "audio/wav":
		return wav.Decode(source)
	case "audio/flac":
		return flac.Decode(source)
	case "audio/mpeg":
		return mp3.Decode(io.NopCloser(source))
	case "audio/ogg":
		return vorbis.Decode(io.NopCloser(source))
	default:
		return nil, beep.Format{}, fmt.Errorf("expected WAV, MP3, FLAC, or Ogg Vorbis audio")
	}
}

const tuiAudioRate = beep.SampleRate(48000)
const tuiAudioBuffer = 40 * time.Millisecond

var initTUISpeaker = sync.OnceValue(func() error {
	return speaker.Init(tuiAudioRate, tuiAudioRate.N(tuiAudioBuffer))
})

func playTUIStream(ctx context.Context, stream beep.Streamer, rate beep.SampleRate) error {
	if rate <= 0 {
		return fmt.Errorf("invalid audio sample rate %d", rate)
	} else if err := initTUISpeaker(); err != nil {
		return fmt.Errorf("opening audio output: %w", err)
	}
	guard := &tuiAudioStream{Streamer: stream}
	done := make(chan struct{})
	speaker.Play(beep.Seq(beep.Resample(4, rate, tuiAudioRate, guard), beep.Callback(func() { close(done) })))
	defer speaker.Clear()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		timer := time.NewTimer(tuiAudioBuffer)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return guard.Err()
		}
	}
}

type tuiAudioStream struct {
	beep.Streamer
	failure error
}

func (s *tuiAudioStream) Stream(samples [][2]float64) (n int, ok bool) {
	defer func() {
		if failure := recover(); failure != nil {
			s.failure = fmt.Errorf("audio decoder failed: %v", failure)
		}
	}()
	return s.Streamer.Stream(samples)
}

func (s *tuiAudioStream) Err() error {
	if s.failure != nil {
		return s.failure
	}
	return s.Streamer.Err()
}
