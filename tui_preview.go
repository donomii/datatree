package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"datahumper/drivers_go/driverlib"
)

const (
	maxPreviewTextBytes = 256 * 1024
)

func isS3Preview(store *Store, node *TUINode) bool {
	if store == nil {
		return false
	}
	handle, ok := store.getHandle(node.Handle.Hid)
	return isS3URL(node.Name) || (ok && strings.HasPrefix(handle.ChildName, "s3-bytes:"))
}

func (window previewWindow) adjacent(delta int, page, size int64) previewWindow {
	end := window.offset + window.length
	switch {
	case delta <= -100000 && window.offset > 0:
		return previewWindow{length: page}
	case delta >= 100000 && end < size:
		return previewWindow{offset: max(0, size-page), length: page, atEnd: true}
	case delta < 0 && window.offset > 0:
		length := min(page, window.offset)
		return previewWindow{offset: window.offset - length, length: length, atEnd: true}
	case delta > 0 && (size < 0 || end < size):
		return previewWindow{offset: end, length: page}
	default:
		return previewWindow{}
	}
}

func (window previewWindow) completeRunes(data []byte) (previewWindow, []byte) {
	if window.offset > 0 {
		for len(data) > 0 && !utf8.RuneStart(data[0]) {
			data = data[1:]
			window.offset++
		}
	}
	if len(data) > 0 {
		last := len(data) - 1
		for last > 0 && !utf8.RuneStart(data[last]) {
			last--
		}
		if !utf8.FullRune(data[last:]) {
			data = data[:last]
		}
	}
	window.length = int64(len(data))
	return window, data
}

// isMountStateKind reports kinds whose handle bytes are a driver mount state, not content.
func isMountStateKind(kind string) bool {
	switch kind {
	case "aws", "kubernetes", "github", "git", "hardware", "usb":
		return true
	default:
		return false
	}
}

func isPlausiblyText(b []byte) bool {
	if len(b) == 0 {
		return true
	} else if bytes.Contains(b, []byte{0}) {
		return false
	} else if !utf8.Valid(b) {
		return false
	} else {
		printable := 0
		total := 0
		for _, r := range string(b) {
			total++
			if r == '\n' || r == '\r' || r == '\t' || (r >= 32 && r != 127) {
				printable++
			} else {
				// non-printable character
			}
		}
		if total == 0 {
			return true
		} else {
			return (printable * 100 / total) >= 85
		}
	}
}

func formatJSONPreview(b []byte) (string, bool) {
	var parsed json.RawMessage
	err := json.Unmarshal(b, &parsed)
	if err != nil {
		return "", false
	} else {
		var out bytes.Buffer
		indentErr := json.Indent(&out, b, "", "  ")
		if indentErr != nil {
			return string(b), true
		} else {
			return out.String(), true
		}
	}
}

// formatBinarySummary describes binary content in words instead of dumping its bytes.
func formatBinarySummary(b []byte, kind string, size int64) string {
	if size < int64(len(b)) {
		size = int64(len(b))
	} else {
		// the node size covers the bytes read
	}
	detected := driverlib.DetectKind(b)
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Binary data, %s (%d bytes).\n", strings.TrimSpace(formatHumanSize(size)), size))
	switch {
	case detected != "" && detected != "raw" && detected != "text" && detected != kind:
		sb.WriteString(fmt.Sprintf("It looks like %s data.\n", detected))
	default:
		// no recognisable signature beyond the node kind
	}
	sb.WriteString("\nPress o to open it in the system viewer, or f to read it with a filter.\n")
	return sb.String()
}

func formatContentPreview(b []byte, kind string, size int64) (string, string) {
	if len(b) == 0 {
		return "text", "(empty file, 0 bytes)"
	} else if mime := driverlib.AudioMIME(b); mime != "" {
		return "audio", mime
	} else if isPlausiblyText(b) {
		if strings.Contains(kind, "json") || (len(b) > 0 && (b[0] == '{' || b[0] == '[')) {
			if pretty, ok := formatJSONPreview(b); ok {
				return "text", pretty
			} else {
				return "text", string(b)
			}
		} else {
			return "text", string(b)
		}
	} else {
		return "text", formatBinarySummary(b, kind, size)
	}
}

func launchExternalViewerPath(filePath string) (string, error) {
	viewerCmd := os.Getenv("VIEWER")
	var cmd *exec.Cmd
	if viewerCmd != "" {
		cmd = exec.Command(viewerCmd, filePath)
	} else if _, openErr := exec.LookPath("/usr/bin/open"); openErr == nil {
		cmd = exec.Command("/usr/bin/open", filePath)
	} else if xdg, xdgErr := exec.LookPath("xdg-open"); xdgErr == nil {
		cmd = exec.Command(xdg, filePath)
	} else {
		return "", fmt.Errorf("no external viewer found (set $VIEWER or use open/xdg-open)")
	}
	startErr := cmd.Start()
	if startErr != nil {
		return "", fmt.Errorf("cannot start viewer command: %v", startErr)
	} else {
		return fmt.Sprintf("Opened in viewer: %s", filepath.Base(filePath)), nil
	}
}

func launchExternalViewer(name string, kind string, data []byte) (string, error) {
	ext := filepath.Ext(name)
	if ext == "" {
		if strings.Contains(kind, "png") {
			ext = ".png"
		} else if strings.Contains(kind, "jpeg") || strings.Contains(kind, "jpg") {
			ext = ".jpg"
		} else if strings.Contains(kind, "gif") {
			ext = ".gif"
		} else if strings.Contains(kind, "pdf") {
			ext = ".pdf"
		} else if strings.Contains(kind, "html") {
			ext = ".html"
		} else if strings.Contains(kind, "json") {
			ext = ".json"
		} else {
			ext = ".dat"
		}
	} else {
		// keep existing extension
	}

	tmpFile, err := os.CreateTemp("", "datatree-view-*"+ext)
	if err != nil {
		return "", fmt.Errorf("cannot create temp file for viewer: %v", err)
	} else {
		tmpPath := tmpFile.Name()
		defer tmpFile.Close()
		_, writeErr := tmpFile.Write(data)
		if writeErr != nil {
			return "", fmt.Errorf("cannot write temp file %s: %v", tmpPath, writeErr)
		} else {
			viewerCmd := os.Getenv("VIEWER")
			var cmd *exec.Cmd
			if viewerCmd != "" {
				cmd = exec.Command(viewerCmd, tmpPath)
			} else if _, openErr := exec.LookPath("/usr/bin/open"); openErr == nil {
				cmd = exec.Command("/usr/bin/open", tmpPath)
			} else if xdg, xdgErr := exec.LookPath("xdg-open"); xdgErr == nil {
				cmd = exec.Command(xdg, tmpPath)
			} else {
				return "", fmt.Errorf("no external viewer found (set $VIEWER or use open/xdg-open)")
			}
			startErr := cmd.Start()
			if startErr != nil {
				return "", fmt.Errorf("cannot start viewer command: %v", startErr)
			} else {
				return fmt.Sprintf("Opened in viewer: %s", filepath.Base(tmpPath)), nil
			}
		}
	}
}
