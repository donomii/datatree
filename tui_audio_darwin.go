package main

import (
	"context"
	"fmt"
	"io"
	"runtime"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var loadAVFoundation = sync.OnceValue(func() error {
	_, err := purego.Dlopen("/System/Library/Frameworks/AVFoundation.framework/AVFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	return err
})

func playTUINativeM4A(ctx context.Context, source io.Reader) error {
	if err := loadAVFoundation(); err != nil {
		return fmt.Errorf("loading AVFoundation: %w", err)
	}
	data, err := io.ReadAll(source)
	if err != nil || len(data) == 0 {
		return fmt.Errorf("reading M4A: %d bytes: %v", len(data), err)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	media := objc.ID(objc.GetClass("NSData")).Send(objc.RegisterName("dataWithBytes:length:"), &data[0], len(data))
	runtime.KeepAlive(data)
	player := objc.ID(objc.GetClass("AVAudioPlayer")).Send(objc.RegisterName("alloc"))
	player = player.Send(objc.RegisterName("initWithData:error:"), media, uintptr(0))
	if player == 0 {
		return fmt.Errorf("AVFoundation could not decode M4A")
	}
	defer player.Send(objc.RegisterName("release"))
	if !objc.Send[bool](player, objc.RegisterName("play")) {
		return fmt.Errorf("AVFoundation could not start M4A playback")
	}
	defer player.Send(objc.RegisterName("stop"))
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	playing := objc.RegisterName("isPlaying")
	for objc.Send[bool](player, playing) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
	return nil
}
