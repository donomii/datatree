package main

import (
	"context"
	"fmt"
	"strings"
	"time"
)

func cancelPendingSearch(state *TUIState) {
	if state.searchCancel != nil {
		state.searchCancel()
		state.searchCancel = nil
	} else {
		// no active search context
	}
}

func commitSpeedsearchNodes(nodes []*TUINode) {
	for _, n := range nodes {
		n.IsSearchMatch = false
		n.IsSearchSynthetic = false
		n.PreSearchExpanded = n.Expanded
		if len(n.Children) > 0 {
			commitSpeedsearchNodes(n.Children)
		} else {
			// leaf node
		}
	}
}

func snapshotPreSearchState(nodes []*TUINode) {
	for _, n := range nodes {
		n.PreSearchExpanded = n.Expanded
		if len(n.Children) > 0 {
			snapshotPreSearchState(n.Children)
		} else {
			// leaf node
		}
	}
}

func restorePreSearchState(nodes []*TUINode) {
	for _, n := range nodes {
		n.Expanded = n.PreSearchExpanded
		n.IsSearchMatch = false
		if len(n.Children) > 0 {
			restorePreSearchState(n.Children)
		} else {
			// leaf node
		}
	}
}

func pruneSyntheticNodes(nodes []*TUINode) []*TUINode {
	filtered := make([]*TUINode, 0, len(nodes))
	for _, n := range nodes {
		if n.IsSearchSynthetic {
			continue
		} else {
			if len(n.Children) > 0 {
				n.Children = pruneSyntheticNodes(n.Children)
			} else {
				// no children
			}
			filtered = append(filtered, n)
		}
	}
	return filtered
}

func updateTreeForSearchQuery(nodes []*TUINode, query string) bool {
	terms := strings.Fields(strings.ToLower(query))
	anyMatch := false
	for _, n := range nodes {
		target := strings.ToLower(n.Name + " " + n.Kind)
		selfMatch := true
		for _, term := range terms {
			if !strings.Contains(target, term) {
				selfMatch = false
				break
			} else {
				// term matched
			}
		}
		n.IsSearchMatch = selfMatch
		childMatch := false
		if len(n.Children) > 0 {
			childMatch = updateTreeForSearchQuery(n.Children, query)
		} else {
			// no children
		}

		if childMatch {
			// Unfold folded/collapsed branch to reveal non-visible matching items!
			n.Expanded = true
			anyMatch = true
		} else if selfMatch {
			anyMatch = true
		} else {
			// no match in this subtree
		}
	}
	return anyMatch
}

func applySpeedsearch(state *TUIState, query string, eventChan chan<- TUIEvent) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		clearSpeedsearch(state)
		return
	} else {
		if !state.searchActive {
			state.searchActive = true
			snapshotPreSearchState(state.rootNodes)
		} else {
			// already active, keep original snapshot
		}

		state.searchQuery = trimmed
		updateTreeForSearchQuery(state.rootNodes, trimmed)
		rebuildFlatList(state)

		cancelPendingSearch(state)
		if state.store != nil {
			// Start deep background search for non-visible items in unopened containers
			ctx, cancel := context.WithCancel(context.Background())
			state.searchCancel = cancel
			state.searchReqID++
			state.activeWorkers++
			state.statusMessage = fmt.Sprintf("Speedsearching %q across folded & unopened containers...", trimmed)
			state.statusTime = time.Now()
			roots := make([]Resource, 0, len(state.rootNodes))
			for _, node := range state.rootNodes {
				if !node.IsSearchSynthetic {
					roots = append(roots, Resource{Name: node.Name, Kind: node.Kind, Size: node.Size, Handle: node.Handle.Hid})
				}
			}
			startBackgroundDeepSearch(ctx, state.store, roots, state.pathRoot == "", trimmed, state.searchReqID, eventChan)
		} else {
			state.statusMessage = fmt.Sprintf("Speedsearch %q (%d items visible)", trimmed, len(state.flatList))
			state.statusTime = time.Now()
		}
	}
}

func commitSpeedsearch(state *TUIState) {
	cancelPendingSearch(state)
	selectedName := ""
	if sel := getSelectedNode(state); sel != nil {
		selectedName = sel.Name
	} else {
		// no selected node
	}
	commitSpeedsearchNodes(state.rootNodes)
	state.searchMode = false
	state.searchActive = false
	state.searchQuery = ""
	state.searchMatches = make([]string, 0)
	rebuildFlatList(state)
	if selectedName != "" {
		state.statusMessage = fmt.Sprintf("Kept tree view at %s", selectedName)
	} else {
		state.statusMessage = "Speedsearch accepted (tree state kept)"
	}
	state.statusTime = time.Now()
}

func jumpToNextSearchMatch(state *TUIState, delta int, eventChan chan<- TUIEvent) {
	total := len(state.flatList)
	if total == 0 {
		return
	} else {
		step := 1
		if delta < 0 {
			step = -1
		} else {
			// forward step
		}
		for offset := 1; offset <= total; offset++ {
			idx := (state.cursorIndex + step*offset + total*2) % total
			if state.flatList[idx].IsSearchMatch {
				state.cursorIndex = idx
				state.selectedID = state.flatList[idx].ID
				ensureCursorVisible(state)
				triggerPreviewLoad(state, eventChan)
				return
			} else {
				// keep scanning for a match
			}
		}
	}
}

func clearSpeedsearch(state *TUIState) {
	cancelPendingSearch(state)
	if !state.searchActive && state.searchQuery == "" {
		state.searchMode = false
		return
	} else {
		state.rootNodes = pruneSyntheticNodes(state.rootNodes)
		restorePreSearchState(state.rootNodes)
		state.searchMode = false
		state.searchActive = false
		state.searchQuery = ""
		state.searchMatches = make([]string, 0)
		state.statusMessage = "Speedsearch cancelled (tree restored)"
		state.statusTime = time.Now()
		rebuildFlatList(state)
	}
}

func integrateSearchMatches(state *TUIState, matches []SearchMatch) {
	for matchIdx, m := range matches {
		currentLevel := &state.rootNodes
		var parentID string = ""

		for pathIdx, seg := range m.Path {
			var found *TUINode
			for _, n := range *currentLevel {
				if n.Name == seg.Name && n.Kind == seg.Kind {
					found = n
					break
				} else {
					// keep looking
				}
			}
			if found == nil {
				segID := seg.Handle
				if segID == "" {
					segID = fmt.Sprintf("search_step_%d_%d", matchIdx, pathIdx)
				} else {
					// use handle
				}
				newNode := &TUINode{
					ID:                segID,
					Name:              seg.Name,
					Kind:              seg.Kind,
					Handle:            ChildHandle{Hid: seg.Handle, Name: seg.Name, Kind: seg.Kind},
					Depth:             pathIdx,
					Expanded:          true,
					Loading:           false,
					ParentID:          parentID,
					Children:          make([]*TUINode, 0),
					IsLeaf:            false,
					IsSearchSynthetic: true,
				}
				*currentLevel = append(*currentLevel, newNode)
				found = newNode
			} else {
				found.Expanded = true
			}
			parentID = found.ID
			currentLevel = &found.Children
		}

		// Insert or mark leaf match
		var leafFound *TUINode
		for _, n := range *currentLevel {
			if n.Name == m.Resource.Name && n.Kind == m.Resource.Kind {
				leafFound = n
				break
			} else {
				// keep looking
			}
		}
		if leafFound == nil {
			leafID := m.Resource.Handle
			if leafID == "" {
				leafID = fmt.Sprintf("search_match_%d", matchIdx)
			} else {
				// use handle
			}
			isLeaf := m.Resource.Kind == "kv" || m.Resource.Kind == "error"
			newLeaf := &TUINode{
				ID:                leafID,
				Name:              m.Resource.Name,
				Kind:              m.Resource.Kind,
				Size:              m.Resource.Size,
				Handle:            ChildHandle{Hid: m.Resource.Handle, Name: m.Resource.Name, Kind: m.Resource.Kind},
				Depth:             len(m.Path),
				Expanded:          false,
				Loading:           false,
				ParentID:          parentID,
				Children:          make([]*TUINode, 0),
				IsLeaf:            isLeaf,
				IsSearchMatch:     true,
				IsSearchSynthetic: true,
			}
			*currentLevel = append(*currentLevel, newLeaf)
		} else {
			leafFound.IsSearchMatch = true
		}
	}
}
