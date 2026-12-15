package main

import (
	"context"
	"strings"
	"time"
)

func rebuildFlatList(state *TUIState) {
	flat := make([]*TUINode, 0, 128)
	var flatten func(nodes []*TUINode, depth int)
	flatten = func(nodes []*TUINode, depth int) {
		for _, node := range nodes {
			node.Depth = depth
			if state.searchQuery != "" && !node.IsSearchMatch && !node.IsSearchSynthetic && !state.nodeMatchesSearch(node) && !nodeHasMatchingDescendant(node, state.searchQuery) {
				continue
			} else {
				flat = append(flat, node)
			}
			if node.Expanded && len(node.Children) > 0 {
				flatten(node.Children, depth+1)
			} else {
				// branch collapsed or no children
			}
		}
	}
	flatten(state.rootNodes, 0)
	state.flatList = flat

	// CURSOR INVARIANT: Never move the cursor off the selection unless the node vanished
	if len(flat) == 0 {
		state.cursorIndex = 0
		state.selectedID = ""
	} else if state.selectedID != "" {
		found := -1
		for i, n := range flat {
			if n.ID == state.selectedID {
				found = i
				break
			} else {
				// keep looking
			}
		}
		if found >= 0 {
			state.cursorIndex = found
		} else {
			// Selected node is hidden or collapsed; clamp cursor to valid index and anchor to visible node
			if state.cursorIndex >= len(flat) {
				state.cursorIndex = len(flat) - 1
			} else if state.cursorIndex < 0 {
				state.cursorIndex = 0
			} else {
				// within bounds
			}
			state.selectedID = flat[state.cursorIndex].ID
		}
	} else {
		state.cursorIndex = 0
		state.selectedID = flat[0].ID
	}
	ensureCursorVisible(state)
}

func ensureCursorVisible(state *TUIState) {
	visibleRows := state.termHeight - 5
	if visibleRows < 1 {
		visibleRows = 1
	} else {
		// valid height
	}
	if state.cursorIndex < state.scrollOffset {
		state.scrollOffset = state.cursorIndex
	} else if state.cursorIndex >= state.scrollOffset+visibleRows {
		state.scrollOffset = state.cursorIndex - visibleRows + 1
	} else {
		// cursor already in view
	}
	if state.scrollOffset < 0 {
		state.scrollOffset = 0
	} else {
		// valid scroll offset
	}
}

func (state *TUIState) nodeMatchesSearch(node *TUINode) bool {
	if state.searchQuery == "" {
		return true
	} else {
		terms := strings.Fields(strings.ToLower(state.searchQuery))
		target := strings.ToLower(node.Name + " " + node.Kind)
		for _, term := range terms {
			if !strings.Contains(target, term) {
				return false
			} else {
				// term matched
			}
		}
		return true
	}
}

func nodeHasMatchingDescendant(node *TUINode, query string) bool {
	terms := strings.Fields(strings.ToLower(query))
	var check func(n *TUINode) bool
	check = func(n *TUINode) bool {
		target := strings.ToLower(n.Name + " " + n.Kind)
		matched := true
		for _, term := range terms {
			if !strings.Contains(target, term) {
				matched = false
				break
			} else {
				// term matched
			}
		}
		if matched {
			return true
		} else {
			for _, child := range n.Children {
				if check(child) {
					return true
				} else {
					// continue checking
				}
			}
			return false
		}
	}
	for _, child := range node.Children {
		if check(child) {
			return true
		} else {
			// keep checking
		}
	}
	return false
}

func getSelectedNode(state *TUIState) *TUINode {
	if state.cursorIndex >= 0 && state.cursorIndex < len(state.flatList) {
		return state.flatList[state.cursorIndex]
	} else {
		return nil
	}
}

func moveCursor(state *TUIState, delta int, eventChan chan<- TUIEvent) {
	if len(state.flatList) == 0 {
		return
	} else {
		newIdx := state.cursorIndex + delta
		if newIdx < 0 {
			newIdx = 0
		} else if newIdx >= len(state.flatList) {
			newIdx = len(state.flatList) - 1
		} else {
			// valid index
		}
		if newIdx != state.cursorIndex {
			state.cursorIndex = newIdx
			state.selectedID = state.flatList[newIdx].ID
			ensureCursorVisible(state)
			schedulePreviewLoad(state)
		} else {
			// no movement
		}
	}
}

func cancelPendingPreview(state *TUIState) {
	if state.previewCancel != nil {
		state.previewCancel()
		state.previewCancel = nil
	} else {
		// no active preview context
	}
}

func schedulePreviewLoad(state *TUIState) {
	cancelPendingPreview(state)
	state.nextWindow = previewWindow{}
	node := getSelectedNode(state)
	if node == nil {
		state.previewPending = false
		state.previewLoading = false
		state.previewContent = ""
		state.previewLines = nil
		state.previewKind = ""
		return
	} else if showNodeMessage(state, node) {
		return
	} else {
		state.previewNodeID = node.ID
		state.previewReqID++
		state.previewPending = true
		state.previewDueAt = time.Now().Add(80 * time.Millisecond)
		state.previewLoading = true
		state.previewScroll = 0
	}
}

func triggerPreviewLoad(state *TUIState, eventChan chan<- TUIEvent) {
	cancelPendingPreview(state)
	window := state.nextWindow
	state.nextWindow = previewWindow{}
	state.previewPending = false
	node := getSelectedNode(state)
	if node == nil {
		state.previewLoading = false
		state.previewContent = ""
		state.previewLines = nil
		state.previewKind = ""
		return
	} else if showNodeMessage(state, node) {
		return
	} else if !splitPreview(state, state.termWidth) {
		state.previewLoading = false
		state.previewKind = ""
		state.previewContent = ""
		state.previewLines = nil
		return
	} else {
		state.previewNodeID = node.ID
		state.previewLoading = true
		state.previewReqID++
		if window.length == 0 {
			window.length = previewPageBytes(state)
		}
		treeWidth := state.termWidth * 55 / 100
		cols := state.termWidth - treeWidth - 1
		if cols < 20 {
			cols = 20
		} else {
			// valid cols
		}
		rows := state.termHeight - 3
		if rows < 10 {
			rows = 10
		} else {
			// valid rows
		}
		ctx, cancel := context.WithCancel(context.Background())
		state.previewCancel = cancel
		startBackgroundPreview(ctx, state.store, node, state.previewReqID, state.sixelSupported, cols, rows, window, eventChan)
	}
}

func expandNodeOnly(state *TUIState, node *TUINode, eventChan chan<- TUIEvent) {
	if node == nil || node.IsLeaf {
		return
	} else if !node.Expanded {
		node.Expanded = true
		node.Error = ""
		if len(node.Children) == 0 && state.store != nil {
			node.Loading = true
			state.activeWorkers++
			state.statusMessage = "Loading " + node.Name + "..."
			state.statusTime = time.Now()
			startBackgroundExpand(state.store, node, "", eventChan)
		} else {
			state.statusMessage = "Expanded " + node.Name
			state.statusTime = time.Now()
		}
		rebuildFlatList(state)
	} else {
		// already expanded
	}
}

func enterOrExpandNode(state *TUIState, eventChan chan<- TUIEvent) {
	node := getSelectedNode(state)
	if node == nil {
		return
	} else if isTUIAudioAction(node) {
		activateTUIAudioAction(state, node, eventChan)
	} else if !node.Expanded && !node.IsLeaf {
		expandNodeOnly(state, node, eventChan)
	} else if node.Expanded && len(node.Children) > 0 {
		firstChildID := node.Children[0].ID
		for i, n := range state.flatList {
			if n.ID == firstChildID {
				state.cursorIndex = i
				state.selectedID = n.ID
				ensureCursorVisible(state)
				triggerPreviewLoad(state, eventChan)
				return
			} else {
				// keep scanning
			}
		}
	} else {
		if !state.previewPane {
			state.previewPane = true
		} else {
			// preview already open
		}
		triggerPreviewLoad(state, eventChan)
	}
}

func previewPageBytes(state *TUIState) int64 {
	cols := state.termWidth - treeColumns(state, state.termWidth) - 1
	rows := bodyRows(state, state.termWidth)
	return int64(max(4, min(maxPreviewTextBytes, cols*rows)))
}

func scrollPreview(state *TUIState, delta int) {
	width := max(1, state.termWidth)
	visibleRows := bodyRows(state, width)
	columns := width - treeColumns(state, width) - 1
	if columns < 1 {
		columns = width
	}
	lineCount := len(previewRows(state, columns))
	if errorBelowTree(state, width) {
		visibleRows = max(1, visibleRows-1)
	}
	maxScroll := lineCount - visibleRows
	if maxScroll < 0 {
		maxScroll = 0
	} else {
		// valid maxScroll
	}
	next := state.previewScroll + delta
	if state.previewKind == "range" && !state.previewLoading && (next < 0 || next > maxScroll) {
		node := getSelectedNode(state)
		if node != nil && node.ID == state.previewNodeID {
			window := state.previewWindow
			if page := window.adjacent(delta, previewPageBytes(state), node.Size); page.length > 0 {
				state.nextWindow = page
				state.previewLoading = true
				state.previewPending = true
				state.previewDueAt = time.Now()
				return
			}
		}
	}
	if next < 0 {
		next = 0
	} else if next > maxScroll {
		next = maxScroll
	} else {
		// within bounds
	}
	state.previewScroll = next
}

func buildNodeDisplayPath(state *TUIState, node *TUINode) string {
	if node == nil {
		return ""
	} else {
		parts := []string{node.Name}
		curParent := node.ParentID
		depthGuard := 0
		for curParent != "" && depthGuard < 64 {
			parent := findNodeByID(state.rootNodes, curParent)
			if parent == nil {
				break
			} else {
				parts = append([]string{parent.Name}, parts...)
				curParent = parent.ParentID
				depthGuard++
			}
		}
		joined := strings.Join(parts, "/")
		if state.rootTarget != "" && state.rootTarget != "Locations" {
			return strings.TrimRight(state.rootTarget, "/") + "/" + joined
		} else {
			return joined
		}
	}
}

func toggleNodeExpansion(state *TUIState, node *TUINode, eventChan chan<- TUIEvent) {
	if node == nil {
		return
	} else if node.Expanded {
		node.Expanded = false
		state.statusMessage = "Collapsed " + node.Name
		state.statusTime = time.Now()
		rebuildFlatList(state)
	} else {
		expandNodeOnly(state, node, eventChan)
	}
}

func collapseCurrentOrParent(state *TUIState, eventChan chan<- TUIEvent) {
	node := getSelectedNode(state)
	if node == nil {
		return
	} else if node.Expanded {
		toggleNodeExpansion(state, node, eventChan)
	} else if node.ParentID != "" {
		for i, n := range state.flatList {
			if n.ID == node.ParentID {
				state.cursorIndex = i
				state.selectedID = n.ID
				ensureCursorVisible(state)
				triggerPreviewLoad(state, eventChan)
				break
			} else {
				// keep looking
			}
		}
	} else {
		// at root node, already collapsed
	}
}
