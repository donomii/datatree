package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/pion/opus"
	"github.com/pion/opus/pkg/oggreader"
)

type tuiOpusStream struct {
	reader   *oggreader.OggReader
	decoder  opus.Decoder
	samples  [5760 * 2]float32 // Maximum Opus packet duration is 120 ms at 48 kHz.
	pending  []float32
	position uint64
	skip     int
	gain     float64
	err      error
}

func decodeTUIOpus(source io.Reader) (*tuiOpusStream, error) {
	reader, header, err := oggreader.NewWith(source)
	switch {
	case err != nil:
		return nil, err
	case header.ChannelMap != 0 || header.Channels < 1 || header.Channels > 2:
		return nil, fmt.Errorf("expected mono or stereo Opus with channel mapping 0")
	}
	tags, _, err := reader.ParseNextPacket()
	if err != nil || !bytes.HasPrefix(tags, []byte("OpusTags")) {
		return nil, fmt.Errorf("expected OpusTags packet: %v", err)
	}
	decoder, err := opus.NewDecoderWithOutput(int(tuiAudioRate), 2)
	if err != nil {
		return nil, err
	}
	return &tuiOpusStream{reader: reader, decoder: decoder, skip: int(header.PreSkip), gain: math.Pow(10, float64(int16(header.OutputGain))/(20*256))}, nil
}

func (s *tuiOpusStream) Stream(out [][2]float64) (int, bool) {
	n := 0
	for n < len(out) {
		switch {
		case len(s.pending) >= 2:
			out[n] = [2]float64{float64(s.pending[0]) * s.gain, float64(s.pending[1]) * s.gain}
			s.pending = s.pending[2:]
			n++
		case !s.nextPacket():
			return n, n > 0
		}
	}
	return n, true
}

func (s *tuiOpusStream) nextPacket() bool {
	packet, page, err := s.reader.ParseNextPacket()
	if err != nil {
		if !errors.Is(err, io.EOF) {
			s.err = err
		}
		return false
	}
	frames, err := s.decoder.DecodeToFloat32(packet, s.samples[:])
	if err != nil {
		s.err = err
		return false
	}
	valid := frames
	switch {
	case page.GranulePosition == 0 || page.GranulePosition == math.MaxUint64:
	case page.GranulePosition <= s.position:
		valid = 0
	case page.GranulePosition-s.position < uint64(frames):
		valid = int(page.GranulePosition - s.position)
	}
	s.position += uint64(frames)
	start := min(s.skip, valid)
	s.skip -= start
	s.pending = s.samples[start*2 : valid*2]
	return true
}

func (s *tuiOpusStream) Err() error {
	return s.err
}
