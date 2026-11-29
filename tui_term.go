package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	ansiReset         = "\x1b[0m"
	ansiBold          = "\x1b[1m"
	ansiDim           = "\x1b[2m"
	ansiUnderline     = "\x1b[4m"
	ansiReverse       = "\x1b[7m"
	ansiClearScreen   = "\x1b[2J"
	ansiClearToEOL    = "\x1b[K"
	ansiClearToEOS    = "\x1b[J"
	ansiCursorHome    = "\x1b[H"
	ansiHideCursor    = "\x1b[?25l"
	ansiShowCursor    = "\x1b[?25h"
	ansiAltScreen     = "\x1b[?1049h"
	ansiExitAltScreen = "\x1b[?1049l"

	// Colors
	ansiFgBlack         = "\x1b[30m"
	ansiFgRed           = "\x1b[31m"
	ansiFgGreen         = "\x1b[32m"
	ansiFgYellow        = "\x1b[33m"
	ansiFgBlue          = "\x1b[34m"
	ansiFgMagenta       = "\x1b[35m"
	ansiFgCyan          = "\x1b[36m"
	ansiFgWhite         = "\x1b[37m"
	ansiFgBrightBlack   = "\x1b[90m"
	ansiFgBrightRed     = "\x1b[91m"
	ansiFgBrightGreen   = "\x1b[92m"
	ansiFgBrightYellow  = "\x1b[93m"
	ansiFgBrightBlue    = "\x1b[94m"
	ansiFgBrightMagenta = "\x1b[95m"
	ansiFgBrightCyan    = "\x1b[96m"
	ansiFgBrightWhite   = "\x1b[97m"

	ansiBgBlack       = "\x1b[40m"
	ansiBgRed         = "\x1b[41m"
	ansiBgGreen       = "\x1b[42m"
	ansiBgYellow      = "\x1b[43m"
	ansiBgBlue        = "\x1b[44m"
	ansiBgMagenta     = "\x1b[45m"
	ansiBgCyan        = "\x1b[46m"
	ansiBgWhite       = "\x1b[47m"
	ansiBgBrightBlack = "\x1b[100m"
	ansiBgNavy        = "\x1b[48;5;17m"
	ansiBgDarkCyan    = "\x1b[48;5;23m"
)

type TerminalSession struct {
	state      *termState
	origStdout io.Writer
	rawMode    bool
	sixel      bool
}

func initTerminal(stdout io.Writer) (*TerminalSession, error) {
	s := &TerminalSession{
		origStdout: stdout,
		rawMode:    false,
		sixel:      detectSixelSupport(),
	}
	state, err := makeTerminalRaw(int(os.Stdin.Fd()))
	if err != nil {
		// Non-interactive or redirection; run without raw mode
		return s, nil
	} else {
		s.state = state
		s.rawMode = true
		_, _ = fmt.Fprint(stdout, ansiAltScreen+ansiHideCursor+ansiClearScreen+ansiCursorHome)
		return s, nil
	}
}

func (s *TerminalSession) Close() {
	if s.rawMode {
		_, _ = fmt.Fprint(s.origStdout, ansiExitAltScreen+ansiShowCursor+ansiReset)
		if s.state != nil {
			_ = restoreTerminalState(s.state)
		} else {
			// no raw state to restore
		}
		s.rawMode = false
	} else {
		// not in raw mode
	}
}

func detectSixelSupport() bool {
	env := os.Getenv("DATATREE_SIXEL")
	if env == "1" || env == "true" {
		return true
	} else if env == "0" || env == "false" {
		return false
	} else {
		term := strings.ToLower(os.Getenv("TERM"))
		prog := strings.ToLower(os.Getenv("TERM_PROGRAM"))
		if strings.Contains(term, "sixel") || strings.Contains(term, "mlterm") || strings.Contains(term, "foot") {
			return true
		} else if strings.Contains(prog, "wezterm") || strings.Contains(prog, "contour") {
			return true
		} else {
			return false
		}
	}
}

func ansiMoveTo(row int, col int) string {
	if row < 1 {
		row = 1
	} else {
		// valid row
	}
	if col < 1 {
		col = 1
	} else {
		// valid col
	}
	return fmt.Sprintf("\x1b[%d;%dH", row, col)
}

func ansiRGBFg(r int, g int, b int) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", r, g, b)
}

func ansiRGBBg(r int, g int, b int) string {
	return fmt.Sprintf("\x1b[48;2;%d;%d;%dm", r, g, b)
}

func visibleWidth(s string) int {
	width := 0
	inEsc := false
	for _, r := range s {
		if inEsc {
			if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
				inEsc = false
			} else {
				// still inside ANSI CSI sequence
			}
		} else if r == 0x1b {
			inEsc = true
		} else {
			width++
		}
	}
	return width
}

func truncateVisible(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	} else {
		var sb strings.Builder
		cols := 0
		inEsc := false
		hasEsc := false
		for _, r := range s {
			if inEsc {
				sb.WriteRune(r)
				if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
					inEsc = false
				} else {
					// continue ANSI sequence
				}
			} else if r == 0x1b {
				inEsc = true
				hasEsc = true
				sb.WriteRune(r)
			} else if cols < maxCols {
				sb.WriteRune(r)
				cols++
			} else {
				// reached visible column limit
				break
			}
		}
		if hasEsc {
			sb.WriteString(ansiReset)
		} else {
			// no reset needed
		}
		return sb.String()
	}
}

func padVisible(s string, targetCols int) string {
	vis := visibleWidth(s)
	if vis > targetCols {
		return truncateVisible(s, targetCols)
	} else if vis < targetCols {
		return s + strings.Repeat(" ", targetCols-vis)
	} else {
		return s
	}
}
