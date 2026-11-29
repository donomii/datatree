package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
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
	var source io.ReadSeeker
	if local {
		file, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("opening audio: %w", err)
		}
		defer file.Close()
		source = file
	} else {
		data, err := store.serveChildRange(node.Handle, 0, -1)
		if err != nil {
			return fmt.Errorf("reading audio bytes: %w", err)
		}
		source = bytes.NewReader(data)
	}
	header, err := io.ReadAll(io.LimitReader(source, maxPreviewTextBytes))
	if err != nil {
		return fmt.Errorf("reading audio header: %w", err)
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewinding audio: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	mime := driverlib.AudioMIME(header)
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
		stream, format, err := decodeTUIAudio(source, mime)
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
