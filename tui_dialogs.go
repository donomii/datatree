package main

import (
	"fmt"
	"strings"
)

func statusRows(state *TUIState, width int) []string {
	// Status line
	statusText := state.statusMessage
	if state.searchMode {
		statusText = fmt.Sprintf("Search: %s_  (%d shown | Enter:keep view  Esc:cancel  ↑↓/Tab:select)", state.searchQuery, len(state.flatList))
	} else if state.urlPromptMode {
		statusText = fmt.Sprintf("Open URL / Path: %s_  (Enter:open  Esc:cancel)", state.urlPromptText)
	} else {
		// normal status
	}

	return wrapMessage(" "+statusText, width)
}

func renderBottomBar(state *TUIState, width int, startRow int, rows []string) string {
	var sb strings.Builder
	if state.statusScrollText != state.statusMessage {
		state.statusScrollText = state.statusMessage
		state.statusScroll = 0
	}
	available := max(1, state.termHeight-startRow)
	state.statusScroll = min(state.statusScroll, max(0, len(rows)-available))
	for _, line := range rows[state.statusScroll:min(len(rows), state.statusScroll+available)] {
		sb.WriteString(ansiMoveTo(startRow, 1))
		sb.WriteString(ansiBgNavy + ansiFgBrightWhite + padMessage(line, width) + ansiReset)
		startRow++
	}

	// Context-aware key guide line
	guide := " ↑↓/jk:Move  Enter/→:Enter  ←/Bksp:Back  Space:Toggle  /:Search  Tab:Preview  o:Open  u:URL  b:Mark  ?:Help  q:Quit"
	if state.searchMode {
		guide = " Enter:Keep Tree & Exit  Esc:Cancel & Restore  ↑↓:Move  Tab/Shift-Tab:Next/Prev Match  Bksp:Edit"
	} else if state.urlPromptMode {
		guide = " Enter:Open URL or Path  Esc:Cancel  Bksp:Delete"
	} else if len(rows) > available {
		guide = fmt.Sprintf(" [ ]:Scroll message  %d-%d of %d", state.statusScroll+1, state.statusScroll+available, len(rows))
	} else if state.previewFocused {
		guide = " [PREVIEW] ↑↓/jk:Scroll  PgUp/PgDn:Page  Home/End:Top/Bottom  Tab/Esc/←:Back to Tree  o:Open External  q:Quit"
	} else {
		// normal tree guide
	}
	if visibleWidth(guide) > width {
		guide = truncateVisible(guide, width-3) + "..."
	} else {
		// fits
	}
	guide = padVisible(guide, width)
	sb.WriteString(ansiMoveTo(startRow, 1))
	sb.WriteString(ansiBgBrightBlack + ansiFgWhite + guide + ansiReset + ansiClearToEOL)
	return sb.String()
}

func renderHelpModal(width int, height int) string {
	boxW := 64
	boxH := 20
	if width < boxW+4 {
		boxW = width - 4
	} else {
		// fits
	}
	if height < boxH+2 {
		boxH = height - 2
	} else {
		// fits
	}

	helpLines := []string{
		"            DATATREE TERMINAL USER INTERFACE HELP              ",
		"          Command letters work in either case.                 ",
		" Navigation:                                                   ",
		"   ↑ / k / Ctrl-P      Move cursor up                          ",
		"   ↓ / j / Ctrl-N      Move cursor down                        ",
		"   PageUp / PageDown   Move page up / down (10 items)          ",
		"   Home or g / End     Jump to top / bottom                    ",
		"                                                               ",
		" Expanding & Collapsing (Multiple ways):                       ",
		"   Enter / → / l       Expand branch or enter first child      ",
		"   +                   Expand branch                           ",
		"   ← / h / Backspace / - Collapse branch or jump to parent     ",
		"   Space               Toggle expand / collapse                ",
		"                                                               ",
		" Speedsearch & Preview:                                        ",
		"   /                   Speedsearch (unfolds hidden items)      ",
		"     Enter in Search   Keep tree state & selection, exit search",
		"     Esc in Search     Cancel search & restore folded state    ",
		"     ↑↓ / Tab in Search Navigate matches live while searching  ",
		"   Tab                 Switch focus between Tree & Preview     ",
		"   v / p               Toggle split preview pane               ",
		"   [ / ]               Scroll preview or message up / down     ",
		"   o / x               Open selected file                     ",
		"   Play / Stop         Audio actions under an expanded file   ",
		"   b                   Toggle bookmark on selected item        ",
		"   u                   Open URL (s3/k8s/http/file) or path     ",
		"   f                   Select byte-filter driver on item       ",
		"   r / Ctrl-R          Reload / refresh node                   ",
		"   ? / F1              Toggle this help dialog                 ",
		"   q / Ctrl-C          Quit Datatree TUI                       ",
		"                                                               ",
		"                 Press Escape, Enter, or q to close            ",
	}

	startRow := (height - len(helpLines)) / 2
	if startRow < 1 {
		startRow = 1
	} else {
		// valid start row
	}
	startCol := (width - boxW) / 2
	if startCol < 1 {
		startCol = 1
	} else {
		// valid start col
	}

	var sb strings.Builder
	for idx, line := range helpLines {
		if len(line) > boxW {
			line = line[:boxW]
		} else if len(line) < boxW {
			line = line + strings.Repeat(" ", boxW-len(line))
		} else {
			// exact width
		}
		row := startRow + idx
		sb.WriteString(ansiMoveTo(row, startCol))
		sb.WriteString(ansiBgNavy + ansiFgBrightWhite + ansiBold + line + ansiReset)
	}
	return sb.String()
}

func renderFilterPickerModal(state *TUIState, width int, height int) string {
	boxW := 50
	boxH := 16
	if width < boxW+4 {
		boxW = width - 4
	} else {
		// fits
	}
	startRow := (height - boxH) / 2
	if startRow < 1 {
		startRow = 1
	} else {
		// valid start row
	}
	startCol := (width - boxW) / 2
	if startCol < 1 {
		startCol = 1
	} else {
		// valid start col
	}

	var sb strings.Builder
	title := " SELECT BYTE FILTER DRIVER "
	titlePad := (boxW - len(title)) / 2
	sb.WriteString(ansiMoveTo(startRow, startCol))
	sb.WriteString(ansiBgDarkCyan + ansiFgBrightWhite + ansiBold + strings.Repeat(" ", titlePad) + title + strings.Repeat(" ", boxW-len(title)-titlePad) + ansiReset)

	maxItems := boxH - 3
	for i := 0; i < maxItems; i++ {
		row := startRow + 1 + i
		sb.WriteString(ansiMoveTo(row, startCol))
		if i < len(state.filterChoices) {
			choice := state.filterChoices[i]
			label := fmt.Sprintf(" %-15s %s", choice.Driver, choice.Description)
			if len(label) > boxW {
				label = label[:boxW]
			} else {
				label = label + strings.Repeat(" ", boxW-len(label))
			}
			if i == state.filterCursor {
				sb.WriteString(ansiBgNavy + ansiFgBrightYellow + ansiBold + label + ansiReset)
			} else {
				sb.WriteString(ansiBgBrightBlack + ansiFgWhite + label + ansiReset)
			}
		} else {
			sb.WriteString(ansiBgBrightBlack + strings.Repeat(" ", boxW) + ansiReset)
		}
	}
	closePrompt := " Press Enter to apply, Esc to cancel "
	sb.WriteString(ansiMoveTo(startRow+boxH-1, startCol))
	sb.WriteString(ansiBgDarkCyan + ansiFgBrightWhite + closePrompt + strings.Repeat(" ", boxW-len(closePrompt)) + ansiReset)
	return sb.String()
}

func renderPreviewLines(state *TUIState, width int, height int) []string {
	lines := make([]string, height)
	for i := range lines {
		lines[i] = strings.Repeat(" ", width)
	}

	if state.previewLoading {
		lines[0] = padVisible(" Loading preview...", width)
		return lines
	} else if state.previewContent == "" {
		lines[0] = padVisible(" No preview available", width)
		return lines
	} else if state.previewKind == "sixel" {
		// Sixel payload is emitted directly after line layout in renderScreen
		return lines
	} else {
		// preview content available
	}

	rawLines := previewRows(state, width)
	scroll := min(max(0, state.previewScroll), max(0, len(rawLines)-height))

	for i := 0; i < height; i++ {
		srcIdx := scroll + i
		if srcIdx < len(rawLines) {
			line := strings.ReplaceAll(rawLines[srcIdx], "\r", "")
			line = strings.ReplaceAll(line, "\t", "    ")
			if state.previewKind == "error" || state.previewKind == "range" {
				lines[i] = padMessage(line, width)
			} else if state.previewKind == "directory" && strings.HasPrefix(line, ansiFgBrightRed) {
				lines[i] = line
			} else {
				lines[i] = padVisible(line, width)
			}
		} else {
			lines[i] = strings.Repeat(" ", width)
		}
	}
	return lines
}

func renderScreen(state *TUIState) string {
	width := state.termWidth
	height := state.termHeight
	if width < 1 {
		width = 1
	} else {
		// valid width
	}
	if height < 4 {
		height = 4
	} else {
		// valid height
	}

	var sb strings.Builder
	sb.WriteString(ansiMoveTo(1, 1))
	sb.WriteString(padVisible(renderTopHeader(state, width), width))

	status := statusRows(state, width)
	bodyHeight := max(1, height-2-len(status))
	treeWidth := treeColumns(state, width)
	previewWidth := max(0, width-treeWidth-1) // 1 column for divider

	var maxNodeSize int64 = 1
	for _, n := range state.flatList {
		if n.Size > maxNodeSize {
			maxNodeSize = n.Size
		} else {
			// keep max
		}
	}

	previewLines := make([]string, bodyHeight)
	treeHeight := bodyHeight
	if previewWidth > 0 {
		previewLines = renderPreviewLines(state, previewWidth, bodyHeight)
	} else if errorBelowTree(state, width) {
		contentsHeight := min(max(1, bodyHeight-1), len(previewRows(state, width)))
		treeHeight = bodyHeight - contentsHeight
		previewLines = renderPreviewLines(state, width, contentsHeight)
	} else {
		// no preview pane
	}

	dividerColor := ansiFgBrightBlack
	if state.previewFocused {
		dividerColor = ansiFgBrightCyan
	} else {
		// tree focused
	}

	tree := treeRows(state, treeWidth, treeHeight, maxNodeSize)
	for row := 0; row < bodyHeight; row++ {
		sb.WriteString(ansiMoveTo(row+2, 1))
		if row >= treeHeight {
			sb.WriteString(previewLines[row-treeHeight])
			continue
		}
		treeCol := ""
		if row < len(tree) {
			treeCol = tree[row]
		} else if row == 0 && len(state.flatList) == 0 && state.activeWorkers > 0 {
			treeCol = padVisible(" Loading...", treeWidth)
		} else {
			treeCol = strings.Repeat(" ", treeWidth)
		}

		if previewWidth > 0 {
			pLine := previewLines[row]
			sb.WriteString(treeCol + dividerColor + "│" + ansiReset + pLine)
		} else {
			sb.WriteString(treeCol)
		}
	}

	sb.WriteString(renderBottomBar(state, width, bodyHeight+2, status))

	if previewWidth > 0 && state.previewKind == "sixel" && !state.previewLoading && state.previewContent != "" && !state.showHelp && !state.showFilterPicker {
		sb.WriteString(ansiMoveTo(2, treeWidth+2))
		sb.WriteString(state.previewContent)
	} else {
		// no sixel overlay
	}

	if state.showHelp {
		sb.WriteString(renderHelpModal(width, height))
	} else if state.showFilterPicker {
		sb.WriteString(renderFilterPickerModal(state, width, height))
	} else {
		// no modal
	}

	return sb.String()
}
