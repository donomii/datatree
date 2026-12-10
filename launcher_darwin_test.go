package main

import (
	"bytes"
	"log"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCocoaLauncherReadsServingURL(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "launcher-test")
	build := exec.Command("clang", "-fobjc-arc", "-framework", "Cocoa", "-o", executable, "macos/launcher_test.m")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building Cocoa launcher test: %v\n%s", err, output)
	}
	const address = "http://127.0.0.1:49152"
	var serverOutput bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&serverOutput)
	logServingURL(address)
	log.SetOutput(previous)
	launcher := exec.Command(executable)
	launcher.Stdin = &serverOutput
	output, err := launcher.CombinedOutput()
	if err != nil || strings.TrimSpace(string(output)) != address {
		t.Fatalf("expected Cocoa launcher to read %q from the server, got %q: %v", address, output, err)
	}
}
