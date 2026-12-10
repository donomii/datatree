package main

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func checkTUIIntegration(_ *Store, fixtureDir string) error {
	tuiStore := NewStore()
	defer tuiStore.stopDrivers()
	tuiStore.rootDirectory = fixtureDir

	w, h := 80, 24
	state := newTUIState(tuiStore, fixtureDir, w, h, true)
	eventChan := make(chan TUIEvent, 32)

	// 1. Load root resources from fixture directory
	resources, err := tuiStore.loadRootDriver()
	if err != nil {
		return fmt.Errorf("tui self-test failed to load root resources: %v", err)
	} else {
		state.rootNodes = buildTUINodesFromResources(resources, "")
		rebuildFlatList(state)
	}

	if len(state.flatList) == 0 {
		return fmt.Errorf("tui self-test expected non-empty root flat list")
	} else {
		// root flat list populated
	}

	// 2. Locate archive.zip specifically
	var targetNode *TUINode
	targetIdx := -1
	for idx, n := range state.flatList {
		if strings.Contains(n.Name, "archive.zip") || n.Kind == "archive" {
			targetNode = n
			targetIdx = idx
			break
		} else {
			// keep searching
		}
	}

	if targetNode == nil {
		return fmt.Errorf("tui self-test could not locate an expandable node in root resources")
	} else {
		// move cursor directly to target node
		delta := targetIdx - state.cursorIndex
		moveCursor(state, delta, eventChan)
	}

	selectedBefore := state.selectedID
	if selectedBefore != targetNode.ID {
		return fmt.Errorf("tui self-test expected selectedID %q, got %q", targetNode.ID, selectedBefore)
	} else {
		// cursor correctly positioned
	}

	// 3. Test expansion via toggleNodeExpansion (simulating Enter / Right / l)
	toggleNodeExpansion(state, targetNode, eventChan)

	// Wait briefly for background load event
	select {
	case ev := <-eventChan:
		handleTUIEvent(state, ev, eventChan)
	case <-time.After(2 * time.Second):
		return fmt.Errorf("tui self-test timed out waiting for background node expansion")
	}

	// 4. CURSOR STABILITY INVARIANT:
	// Verify that after child nodes were loaded and inserted into the flatList,
	// the cursor remains anchored on targetNode!
	if state.selectedID != selectedBefore {
		return fmt.Errorf("tui cursor stability invariant failed: selectedID changed from %q to %q", selectedBefore, state.selectedID)
	} else if state.flatList[state.cursorIndex].ID != selectedBefore {
		return fmt.Errorf("tui cursor stability invariant failed: cursorIndex points to node %q instead of %q", state.flatList[state.cursorIndex].ID, selectedBefore)
	} else {
		// Invariant holds
	}

	if err := checkTUICursorPath(fixtureDir, targetNode); err != nil {
		return err
	}

	// 5. Test speedsearch on non-visible items:
	// First collapse targetNode so its children (e.g. inner.txt) become non-visible.
	targetNode.Expanded = false
	rebuildFlatList(state)
	for _, n := range state.flatList {
		if strings.Contains(n.Name, "inner.txt") {
			return fmt.Errorf("tui self-test expected inner.txt to be non-visible while archive is collapsed")
		} else {
			// not visible as expected
		}
	}

	// Speedsearch specifically searches non-visible items inside folded branches!
	applySpeedsearch(state, "inner", eventChan)
	foundRevealed := false
	for _, n := range state.flatList {
		if strings.Contains(n.Name, "inner.txt") && n.IsSearchMatch {
			foundRevealed = true
			break
		} else {
			// keep searching
		}
	}
	if !foundRevealed {
		return fmt.Errorf("tui speedsearch failed to reveal non-visible inner.txt inside folded archive")
	} else {
		// non-visible item in folded branch successfully revealed!
	}

	// Clearing speedsearch restores the folded branch state
	clearSpeedsearch(state)
	if targetNode.Expanded {
		return fmt.Errorf("tui speedsearch clear failed: expected archive to fold back up")
	} else {
		// restored pre-search folded state
	}

	// Re-run speedsearch and press Enter (commitSpeedsearch) to verify tree state and view are kept
	applySpeedsearch(state, "inner", eventChan)
	commitSpeedsearch(state)
	if state.searchMode || state.searchActive || state.searchQuery != "" {
		return fmt.Errorf("tui speedsearch commit failed: expected search cleared")
	} else if !targetNode.Expanded {
		return fmt.Errorf("tui speedsearch commit failed: expected archive to remain expanded")
	} else {
		// committed speedsearch kept expanded tree state
	}

	// 6. Test image rendering (half-block, ASCII, sixel)
	testImg := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			testImg.Set(x, y, color.RGBA{R: uint8(x * 30), G: uint8(y * 30), B: 200, A: 255})
		}
	}
	hb := renderImageHalfBlock(testImg, 20, 10)
	if !strings.Contains(hb, "▀") {
		return fmt.Errorf("tui image half-block rendering missing half-block glyph ▀")
	} else {
		// half block verified
	}
	sixel, sixelErr := renderImageSixel(testImg, 20, 10)
	if sixelErr != nil || !strings.HasPrefix(sixel, "\x1bPq") {
		return fmt.Errorf("tui image sixel rendering failed: %v", sixelErr)
	} else {
		// sixel verified
	}

	// 7. Verify full screen rendering
	screen := renderScreen(state)
	if !strings.Contains(screen, "DATATREE") || !strings.Contains(screen, "Move") {
		return fmt.Errorf("tui screen rendering missing required header or key guide")
	} else {
		// screen rendering verified
	}

	return nil
}

func checkTUICursorPath(fixtureDir string, archive *TUINode) error {
	child := matchTUINode(archive.Children, "inner.txt", 0)
	if child == nil {
		return fmt.Errorf("dt path fixture missing inner.txt")
	}
	state := newTUIState(nil, fixtureDir, 80, 24, false)
	state.pathRoot = fixtureDir
	state.rootNodes = []*TUINode{archive}
	state.selectedID = child.ID
	rebuildFlatList(state)
	start, err := prepareTUIPath([]string{cursorTUIPath(state)})
	if err != nil {
		return err
	}
	store := NewStore()
	defer store.stopDrivers()
	resources, err := loadTUIPathRoot(store, &start)
	if err != nil {
		return err
	}
	roots := buildTUINodesFromResources(resources, "")
	node, err := walkTUIPath(context.Background(), store, roots, start)
	if err != nil || node == nil || node.Name != child.Name || node.ParentID == "" {
		return fmt.Errorf("dt path did not restore the archive child: %v", err)
	}
	state.store = store
	opened := make(chan TUIEvent, 1)
	handleOpenURL(state, filepath.Join(fixtureDir, archive.Name, child.Name), opened)
	var event TUIEvent
	select {
	case event = <-opened:
	case <-time.After(5 * time.Second):
		return fmt.Errorf("terminal Open URL / Path did not finish opening %q: %s", child.Name, state.statusMessage)
	}
	selected := findNodeByID(event.PathNodes, event.NodeID)
	if event.Type != "root_loaded" || event.Error != "" || selected == nil || selected.Name != child.Name || selected.ParentID == "" {
		return fmt.Errorf("terminal Open URL / Path did not select %q inside %q: %s", child.Name, archive.Name, event.Error)
	}
	previous, existed := os.LookupEnv("DATATREE_ALLOW_PRIVATE_IPS")
	if err := os.Setenv("DATATREE_ALLOW_PRIVATE_IPS", "1"); err != nil {
		return err
	}
	defer func() {
		if existed {
			os.Setenv("DATATREE_ALLOW_PRIVATE_IPS", previous)
		} else {
			os.Unsetenv("DATATREE_ALLOW_PRIVATE_IPS")
		}
	}()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"nested":{"current-document":"visible"}}`)
	}))
	defer server.Close()
	target := server.URL + "/document.json"
	handleOpenURL(state, target, opened)
	latest := <-opened
	if latest.Error != "" {
		return fmt.Errorf("terminal open %s: %s", target, latest.Error)
	}
	preview := make(chan TUIEvent, 2)
	defer cancelPendingPreview(state)
	handleTUIEvent(state, latest, preview)
	handleTUIEvent(state, event, preview)
	if state.pathRoot != target {
		return fmt.Errorf("stale navigation restored %q after opening %q", state.pathRoot, target)
	}
	if raw, err := store.serveChildRange(selected.Handle, 0, 5); err != nil || string(raw) != "inner" {
		return fmt.Errorf("previous terminal view lost its active handle: got %q, %v", raw, err)
	}
	applySpeedsearch(state, "current-document", opened)
	search := <-opened
	if search.Type != "search_matches" || len(search.Matches) != 1 || !strings.Contains(search.Matches[0].Resource.Name, "current-document") {
		return fmt.Errorf("terminal search under %s missed the nested field: %+v", target, search.Matches)
	}
	return nil
}
