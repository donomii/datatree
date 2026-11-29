package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"datahumper/drivers_go/driverlib"
	"datahumper/drivers_go/filters"
)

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
