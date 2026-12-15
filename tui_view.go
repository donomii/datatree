package main

import (
	"fmt"
	"strings"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func formatHumanSize(bytes int64) string {
	if bytes < 0 {
		return "      -"
	} else if bytes < 1024 {
		return fmt.Sprintf("%5d B", bytes)
	} else if bytes < 1024*1024 {
		return fmt.Sprintf("%4.1f KB", float64(bytes)/1024.0)
	} else if bytes < 1024*1024*1024 {
		return fmt.Sprintf("%4.1f MB", float64(bytes)/(1024.0*1024.0))
	} else {
		return fmt.Sprintf("%4.1f GB", float64(bytes)/(1024.0*1024.0*1024.0))
	}
}

func getKindBadge(kind string) (string, string) {
	lower := strings.ToLower(kind)
	if lower == tuiAudioPlayKind || lower == tuiAudioStopKind {
		return "[ACT]", ansiFgBrightCyan
	} else if strings.Contains(lower, "directory") {
		return "[DIR]", ansiFgBrightCyan
	} else if strings.Contains(lower, "archive") || strings.Contains(lower, "zip") || strings.Contains(lower, "tar") || strings.Contains(lower, "gz") {
		return "[ZIP]", ansiFgBrightMagenta
	} else if strings.Contains(lower, "json") || strings.Contains(lower, "csv") || strings.Contains(lower, "tsv") || strings.Contains(lower, "yaml") || strings.Contains(lower, "xml") || strings.Contains(lower, "toml") || strings.Contains(lower, "sqlite") {
		return "[DAT]", ansiFgBrightGreen
	} else if strings.Contains(lower, "image") || strings.Contains(lower, "png") || strings.Contains(lower, "jpg") || strings.Contains(lower, "gif") {
		return "[IMG]", ansiFgBrightMagenta
	} else if strings.Contains(lower, "k8s") || strings.Contains(lower, "kube") {
		return "[K8S]", ansiFgBrightBlue
	} else if strings.Contains(lower, "aws") || strings.Contains(lower, "s3") {
		return "[AWS]", ansiFgBrightYellow
	} else if strings.Contains(lower, "git") {
		return "[GIT]", ansiFgYellow
	} else if strings.Contains(lower, "error") {
		return "[ERR]", ansiFgBrightRed
	} else if strings.Contains(lower, "hardware") || strings.Contains(lower, "usb") {
		return "[HW ]", ansiFgCyan
	} else if strings.Contains(lower, "url") {
		return "[URL]", ansiFgBrightCyan
	} else {
		return "[TXT]", ansiFgWhite
	}
}

func renderSizeGauge(size int64, maxSize int64, width int) string {
	if width < 4 {
		return ""
	} else if size <= 0 || maxSize <= 0 {
		return "[" + strings.Repeat(" ", width-2) + "]"
	} else {
		barWidth := width - 2
		ratio := float64(size) / float64(maxSize)
		if ratio > 1.0 {
			ratio = 1.0
		} else if ratio < 0.0 {
			ratio = 0.0
		} else {
			// valid ratio
		}
		filled := int(ratio * float64(barWidth))
		if filled > barWidth {
			filled = barWidth
		} else {
			// keep filled
		}
		empty := barWidth - filled
		return "[" + ansiFgBrightGreen + strings.Repeat("#", filled) + ansiReset + strings.Repeat(" ", empty) + "]"
	}
}

func renderTopHeader(state *TUIState, width int) string {
	appTitle := " DATATREE "
	spinner := " "
	if state.activeWorkers > 0 {
		frame := spinnerFrames[state.spinnerIndex%len(spinnerFrames)]
		spinner = fmt.Sprintf(" %s Busy:%d ", frame, state.activeWorkers)
	} else {
		spinner = " Idle "
	}

	loc := state.rootTarget
	if loc == "" {
		loc = "Locations"
	} else {
		// keep rootTarget
	}

	avail := width - visibleWidth(appTitle) - visibleWidth(spinner) - 4
	if avail < 10 {
		avail = 10
	} else {
		// valid avail
	}
	locRunes := []rune(loc)
	if len(locRunes) > avail {
		loc = "..." + string(locRunes[len(locRunes)-avail+3:])
	} else {
		// fits in width
	}

	padding := width - visibleWidth(appTitle) - visibleWidth(loc) - visibleWidth(spinner) - 2
	if padding < 0 {
		padding = 0
	} else {
		// valid padding
	}

	return ansiBgNavy + ansiFgBrightWhite + ansiBold + appTitle + ansiReset +
		ansiBgNavy + ansiFgCyan + " " + loc + " " + strings.Repeat(" ", padding) + ansiReset +
		ansiBgNavy + ansiFgBrightYellow + spinner + ansiReset + ansiClearToEOL
}

func hasSiblingAfter(flatList []*TUINode, idx int, depth int) bool {
	for i := idx + 1; i < len(flatList); i++ {
		if flatList[i].Depth < depth {
			return false
		} else if flatList[i].Depth == depth {
			return true
		} else {
			// deeper descendant, keep scanning
		}
	}
	return false
}

func buildTreePrefix(flatList []*TUINode, idx int) string {
	node := flatList[idx]
	if node.Depth <= 0 {
		return ""
	} else {
		var sb strings.Builder
		for d := 1; d < node.Depth; d++ {
			if hasSiblingAfter(flatList, idx, d) {
				sb.WriteString("│ ")
			} else {
				sb.WriteString("  ")
			}
		}
		if hasSiblingAfter(flatList, idx, node.Depth) {
			sb.WriteString("├─")
		} else {
			sb.WriteString("└─")
		}
		return sb.String()
	}
}

func renderTreeRow(node *TUINode, prefix string, isSelected bool, treeWidth int, maxSize int64) string {
	if nodeMessage(node) != "" {
		color := ansiFgBrightRed
		if isSelected {
			color = ansiBgDarkCyan + ansiFgBrightWhite + ansiBold
		}
		if visibleWidth(prefix)+5 > treeWidth {
			prefix = ""
		}
		return color + padVisible(prefix+"Error", treeWidth) + ansiReset
	}
	expIcon := "• "
	if node.Loading {
		expIcon = "⠋ "
	} else if !node.IsLeaf {
		if node.Expanded {
			expIcon = "▾ "
		} else {
			expIcon = "▸ "
		}
	} else {
		expIcon = "• "
	}

	badge, badgeColor := getKindBadge(node.Kind)
	sizeStr := formatHumanSize(node.Size)
	gaugeWidth := 10
	gauge := renderSizeGauge(node.Size, maxSize, gaugeWidth)
	bookmarkStr := ""
	bookmarkCols := 0
	if node.Bookmarked {
		bookmarkStr = ansiFgBrightYellow + "★" + ansiReset
		bookmarkCols = 1
	} else {
		// not bookmarked
	}

	prefixCols := visibleWidth(prefix)
	expCols := 2
	badgeCols := visibleWidth(badge)
	sizeCols := visibleWidth(sizeStr)
	fixedCols := prefixCols + expCols + badgeCols + 1 + bookmarkCols + 1 + sizeCols + 1 + gaugeWidth
	nameWidth := treeWidth - fixedCols
	if nameWidth < 6 {
		nameWidth = 6
	} else {
		// valid name width
	}

	nameRunes := []rune(node.Name)
	name := node.Name
	if len(nameRunes) > nameWidth {
		if nameWidth > 3 {
			name = string(nameRunes[:nameWidth-3]) + "..."
		} else {
			name = string(nameRunes[:nameWidth])
		}
	} else {
		name = name + strings.Repeat(" ", nameWidth-len(nameRunes))
	}

	nameDisplay := name
	if node.IsSearchMatch {
		nameDisplay = ansiFgBrightYellow + ansiBold + name + ansiReset
	} else {
		nameDisplay = name
	}

	rowStr := ""
	if isSelected {
		rowStr = ansiBgDarkCyan + ansiFgBrightWhite + ansiBold +
			prefix + expIcon + badge + ansiReset + ansiBgDarkCyan + " " +
			bookmarkStr + nameDisplay + ansiBgDarkCyan + " " + sizeStr + " " + gauge + ansiReset
	} else {
		rowStr = ansiFgBrightBlack + prefix + expIcon + ansiReset +
			badgeColor + badge + ansiReset + " " +
			bookmarkStr + nameDisplay + " " + ansiFgBrightBlack + sizeStr + ansiReset + " " +
			gauge
	}

	vis := visibleWidth(rowStr)
	if vis > treeWidth {
		rowStr = truncateVisible(rowStr, treeWidth)
	} else if vis < treeWidth {
		if isSelected {
			rowStr += ansiBgDarkCyan + strings.Repeat(" ", treeWidth-vis) + ansiReset
		} else {
			rowStr += strings.Repeat(" ", treeWidth-vis)
		}
	} else {
		// exact width
	}
	return rowStr
}
