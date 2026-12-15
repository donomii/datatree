package main

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/rivo/uniseg"
)

func nodeMessage(node *TUINode) string {
	if node.Error != "" {
		return node.Error
	} else if node.Kind == "error" {
		return node.Name
	}
	return ""
}

func showNodeMessage(state *TUIState, node *TUINode) bool {
	message := nodeMessage(node)
	if message == "" {
		return false
	}
	state.previewNodeID = node.ID
	state.previewReqID++
	state.previewLoading = false
	state.previewPending = false
	state.previewKind = "error"
	state.previewContent = message
	state.previewLines = strings.Split(message, "\n")
	state.previewScroll = 0
	return true
}

// Provider messages can contain terminal controls. Only Datatree may position the cursor.
func messageText(text string) string {
	var out strings.Builder
	for _, r := range strings.ReplaceAll(text, "\r\n", "\n") {
		switch {
		case r == '\n' || r == '\r':
			out.WriteByte('\n')
		case r == '\t':
			out.WriteString("    ")
		case unicode.IsControl(r):
			fmt.Fprintf(&out, "\\x%02x", r)
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

func wrapMessage(text string, width int) []string {
	var lines []string
	for _, line := range strings.Split(messageText(text), "\n") {
		start, split, cols, splitCols := 0, 0, 0, 0
		clusters := uniseg.NewGraphemes(line)
		for clusters.Next() {
			left, right := clusters.Positions()
			if cols+clusters.Width() > width && left > start {
				if split <= start {
					split, splitCols = left, cols
				}
				lines = append(lines, line[start:split])
				start, cols = split, cols-splitCols
				if cols+clusters.Width() > width && left > start {
					lines = append(lines, line[start:left])
					start, cols = left, 0
				}
			}
			cols += clusters.Width()
			if clusters.LineBreak() == uniseg.LineCanBreak {
				split, splitCols = right, cols
			}
		}
		lines = append(lines, line[start:])
	}
	return lines
}

func padMessage(line string, width int) string {
	return line + strings.Repeat(" ", max(0, width-uniseg.StringWidth(line)))
}

func splitPreview(state *TUIState, width int) bool {
	return state.previewPane && width >= 80
}

func treeColumns(state *TUIState, width int) int {
	if splitPreview(state, width) {
		return width * 55 / 100
	}
	return width
}

func bodyRows(state *TUIState, width int) int {
	return max(1, state.termHeight-2-len(statusRows(state, width)))
}

func scrollMessage(state *TUIState, delta int) {
	rows := statusRows(state, max(1, state.termWidth))
	if limit := len(rows) - max(1, state.termHeight-3); limit > 0 {
		step := min(5, max(1, state.termHeight-3))
		state.statusScroll = min(limit, max(0, state.statusScroll+min(step, max(-step, delta))))
	} else {
		scrollPreview(state, delta)
	}
}

func errorBelowTree(state *TUIState, width int) bool {
	return state.previewKind == "error" && !state.previewLoading && !splitPreview(state, width)
}

func treeRows(state *TUIState, width, height int, maxSize int64) []string {
	start := max(state.scrollOffset, state.cursorIndex-height+1)
	var rows []string
	for i := start; i < len(state.flatList) && len(rows) < height; i++ {
		prefix := buildTreePrefix(state.flatList, i)
		rows = append(rows, renderTreeRow(state.flatList[i], prefix, i == state.cursorIndex, width, maxSize))
	}
	return rows
}

func previewRows(state *TUIState, width int) []string {
	if state.previewKind == "error" || state.previewKind == "range" {
		return wrapMessage(state.previewContent, width)
	}
	lines := state.previewLines
	if len(lines) == 0 && state.previewContent != "" {
		lines = strings.Split(state.previewContent, "\n")
	}
	if state.previewKind != "directory" {
		return lines
	}
	var rows []string
	for _, line := range lines {
		if strings.HasPrefix(line, "[ERR] ") {
			for _, part := range wrapMessage(line, width) {
				rows = append(rows, ansiFgBrightRed+padMessage(part, width)+ansiReset)
			}
		} else {
			rows = append(rows, line)
		}
	}
	return rows
}
