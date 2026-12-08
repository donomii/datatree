package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"datahumper/drivers_go/driverlib"
	"datahumper/drivers_go/filters"
)

func TestTerminalAudioFallback(t *testing.T) {
	unplayable := errors.New("unsupported by built-in decoder")
	cases := []struct {
		name, mime             string
		playError              error
		cancel, fallback, fail bool
	}{
		{"built-in succeeds", "audio/wav", nil, false, false, false},
		{"built-in fails", "audio/ogg", unplayable, false, true, false},
		{"user stops", "audio/wav", unplayable, true, false, true},
		{"not audio", "", unplayable, false, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			opens := 0
			opened, err := playRecognizedTUIAudio(ctx, tc.mime, func() error {
				if tc.cancel {
					cancel()
				}
				return tc.playError
			}, func() error {
				opens++
				return nil
			})
			if (err != nil) != tc.fail || opened != tc.fallback || (opens == 1) != tc.fallback {
				t.Fatalf("fallback opened %d times, reported %v, error %v", opens, opened, err)
			}
		})
	}
}

func TestTerminalWAVDecode(t *testing.T) {
	wave := "RIFF\x28\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00" +
		"\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x04\x00\x00\x00\x00\x40\x00\xc0"
	stream, format, err := decodeTUIAudio(strings.NewReader(wave), "audio/wav")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var samples [2][2]float64
	n, _ := stream.Stream(samples[:])
	if n != 2 || format.SampleRate != 8000 || samples[0][0] < 0.49 || samples[1][0] > -0.49 || samples[0][0] != samples[0][1] {
		t.Fatalf("unexpected decoded WAV: %d frames at %d Hz: %v", n, format.SampleRate, samples)
	}
}

func TestAudioDetectionAndFilter(t *testing.T) {
	oggPage := "OggS\x00" + strings.Repeat("\x00", 21) + "\x01\x08"
	tests := []struct{ name, raw, mime, kind string }{
		{"WAVE", "RIFF\x04\x00\x00\x00WAVE", "audio/wav", "audio"},
		{"MP3", "\xff\xfb\x90\x64", "audio/mpeg", "audio"},
		{"ID3 MP3", "ID3\x04\x00\x00\x00\x00\x00\x00\xff\xfb\x90\x64", "audio/mpeg", "audio"},
		{"FLAC", "fLaC\x00\x00\x00\x22", "audio/flac", "audio"},
		{"Opus", oggPage + "OpusHead", "audio/ogg", "audio"},
		{"Vorbis", oggPage + "\x01vorbis\x00", "audio/ogg", "audio"},
		{"M4A", "\x00\x00\x00\x10ftypM4A \x00\x00\x00\x00", "audio/mp4", "audio"},
		{"AVI", "RIFF\x04\x00\x00\x00AVI ", "", "riff"},
		{"MP4", "\x00\x00\x00\x10ftypmp42\x00\x00\x00\x00", "", "mp4"},
		{"Ogg video", oggPage + "\x80theora\x00", "", "raw"},
		{"truncated Ogg", oggPage, "", "raw"},
		{"ID3 without audio", "ID3\x04\x00\x00\x00\x00\x00\x00", "", "raw"},
	}
	parse, ok := filters.Parser("audio_driver")
	if !ok {
		t.Fatal("audio driver is not registered")
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			raw := []byte(test.raw)
			if mime, kind := driverlib.AudioMIME(raw), driverlib.DetectKind(raw); mime != test.mime || kind != test.kind {
				t.Fatalf("got MIME %q and kind %q; want %q and %q", mime, kind, test.mime, test.kind)
			}
			resources, _, err := parse(raw)
			switch {
			case test.mime == "" && err == nil:
				t.Fatal("audio driver accepted a non-audio header")
			case test.mime != "" && (err != nil || len(resources) != 1 || resources[0].Name != "Audio MIME type: "+test.mime):
				t.Fatalf("unexpected audio metadata: %+v, %v", resources, err)
			}
		})
	}
}

func TestParquetDetection(t *testing.T) {
	if got := driverlib.KindForName("delivery.snappy.PARQUET"); got != "parquet" {
		t.Errorf("compressed Parquet filename classified as %q", got)
	}
	if got := driverlib.DetectKind(parquetFixture); got != "parquet" {
		t.Errorf("Parquet file signature classified as %q", got)
	}
	if got := driverlib.DetectKind([]byte("PAR1 is a file signature: PAR1")); got != "text" {
		t.Errorf("ordinary text mentioning PAR1 classified as %q", got)
	}
}

func TestFormatCatalogAndRouting(t *testing.T) {
	store := NewStore()
	defer store.stopDrivers()
	router := http.NewServeMux()
	mountFilterCatalog(router)
	request := httptest.NewRequest("GET", "/api/formats", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	var formats []driverlib.FilterInfo
	switch err := json.Unmarshal(response.Body.Bytes(), &formats); {
	case err != nil:
		t.Fatal(err)
	default:
	}
	switch {
	case response.Code != 200 || len(formats) != len(store.listDrivers()):
		t.Fatalf("catalog mismatch: %d %d", response.Code, len(formats))
	default:
	}
	seen := map[string]bool{}
	for _, format := range formats {
		switch {
		case seen[format.Driver] || format.Description == "":
			t.Fatalf("invalid format metadata: %+v", format)
		default:
			seen[format.Driver] = true
		}
		driver, ok := driverForKind(format.Kind)
		switch {
		case !ok || driver != format.Driver:
			t.Errorf("kind %s routes to %s expected %s", format.Kind, driver, format.Driver)
		default:
		}
		for _, extension := range format.Extensions {
			filename := "example" + strings.ToUpper(extension)
			switch kind := driverlib.KindForName(filename); kind {
			case format.Kind:
			default:
				t.Errorf("%s routes to %s expected %s", filename, kind, format.Kind)
			}
		}
	}
}
