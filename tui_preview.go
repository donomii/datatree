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
	maxPreviewHexBytes  = 4096
)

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

func formatHexDump(b []byte, maxBytes int) string {
	if len(b) > maxBytes {
		b = b[:maxBytes]
	} else {
		// within limit
	}
	var sb strings.Builder
	for i := 0; i < len(b); i += 16 {
		chunkEnd := i + 16
		if chunkEnd > len(b) {
			chunkEnd = len(b)
		} else {
			// complete chunk
		}
		chunk := b[i:chunkEnd]

		sb.WriteString(fmt.Sprintf("%08x  ", i))
		for j := 0; j < 16; j++ {
			if j == 8 {
				sb.WriteString(" ")
			} else {
				// normal spacing
			}
			if j < len(chunk) {
				sb.WriteString(fmt.Sprintf("%02x ", chunk[j]))
			} else {
				sb.WriteString("   ")
			}
		}
		sb.WriteString(" |")
		for _, ch := range chunk {
			if ch >= 32 && ch <= 126 {
				sb.WriteByte(ch)
			} else {
				sb.WriteByte('.')
			}
		}
		sb.WriteString("|\n")
	}
	return sb.String()
}

func formatContentPreview(b []byte, kind string) (string, string) {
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
		return "hex", formatHexDump(b, maxPreviewHexBytes)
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
