package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func buildTUINodesFromResources(resources []Resource, parentID string) []*TUINode {
	nodes := make([]*TUINode, 0, len(resources))
	for idx, r := range resources {
		nodeID := r.Handle
		if nodeID == "" {
			nodeID = fmt.Sprintf("%s_child_%d", parentID, idx)
		} else {
			// use handle
		}

		isLeaf := r.Kind == "kv" || r.Kind == "error" || r.Kind == "diff-delete" || r.Kind == "diff-add" || r.Kind == "diff-meta" || r.Kind == "diff-context"
		node := &TUINode{
			ID:       nodeID,
			Name:     r.Name,
			Kind:     r.Kind,
			Size:     r.Size,
			Handle:   ChildHandle{Hid: r.Handle, Name: r.Name, Kind: r.Kind},
			Depth:    0,
			Expanded: false,
			Loading:  false,
			ParentID: parentID,
			Children: make([]*TUINode, 0),
			IsLeaf:   isLeaf,
		}
		nodes = append(nodes, node)
	}
	return nodes
}

func findNodeByID(nodes []*TUINode, id string) *TUINode {
	for _, n := range nodes {
		if n.ID == id {
			return n
		} else {
			if child := findNodeByID(n.Children, id); child != nil {
				return child
			} else {
				// keep searching
			}
		}
	}
	return nil
}

var errTUIInterrupted = errors.New("terminal interrupted")

func RunTUI(store *Store, target tuiStartPath) error {
	origLogOut := log.Writer()
	log.SetOutput(io.Discard)
	defer log.SetOutput(origLogOut)

	var exitPath string
	term, err := initTerminal(os.Stderr)
	if err != nil {
		return fmt.Errorf("failed to initialize terminal: %v", err)
	} else {
		defer func() {
			term.Close()
			if exitPath != "" {
				fmt.Fprintln(os.Stdout, exitPath)
			}
		}()
	}

	w, h, sizeErr := getTerminalSize(int(os.Stderr.Fd()))
	if sizeErr != nil {
		w, h = 80, 24
	} else {
		// size measured
	}

	state := newTUIState(store, "Locations", w, h, term.sixel)
	state.pathRoot = target.root
	eventChan := make(chan TUIEvent, 128)
	interrupt := make(chan struct{})

	// Spawning background key reader
	go func() {
		buf := make([]byte, 64)
		for {
			n, readErr := os.Stdin.Read(buf)
			if readErr != nil {
				break
			} else if n > 0 {
				keys := parseTerminalInput(buf[:n])
				for _, k := range keys {
					if k.Type == KeyCtrlC {
						close(interrupt)
						return
					}
					eventChan <- TUIEvent{Type: "key", Key: k}
				}
			} else {
				// 0 bytes read
			}
		}
	}()

	// Start initial root loading
	state.activeWorkers++
	state.statusMessage = "Loading root resources..."
	pathCtx, cancelPath := context.WithCancel(context.Background())
	defer cancelPath()
	startBackgroundTUIPath(pathCtx, store, target, eventChan)

	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	tickCount := 0

	// Initial render
	_, _ = fmt.Fprint(term.origStdout, renderScreen(state))

	for state.running {
		select {
		case <-interrupt:
			return errTUIInterrupted
		case ev := <-eventChan:
			handleTUIEvent(state, ev, eventChan)
			// Coalesce bursts of queued events so rapid navigation never lags or jams
			drained := 0
			for drained < 32 && state.running {
				select {
				case nextEv := <-eventChan:
					handleTUIEvent(state, nextEv, eventChan)
					drained++
				default:
					drained = 32
				}
			}
			if state.running {
				_, _ = fmt.Fprint(term.origStdout, renderScreen(state))
			} else {
				// exiting
			}
		case <-ticker.C:
			tickCount++
			needRender := false
			if state.previewPending && !time.Now().Before(state.previewDueAt) {
				triggerPreviewLoad(state, eventChan)
				needRender = true
			} else {
				// preview debounce not due
			}
			curW, curH, err := getTerminalSize(int(os.Stderr.Fd()))
			if err == nil && (curW != state.termWidth || curH != state.termHeight) {
				wasVisible := splitPreview(state, state.termWidth)
				state.termWidth = curW
				state.termHeight = curH
				ensureCursorVisible(state)
				if !wasVisible && splitPreview(state, curW) {
					triggerPreviewLoad(state, eventChan)
				}
				needRender = true
			} else {
				// same size
			}
			if tickCount%3 == 0 && state.activeWorkers > 0 {
				state.spinnerIndex++
				needRender = true
			} else {
				// idle or between spinner frames
			}
			if needRender {
				_, _ = fmt.Fprint(term.origStdout, renderScreen(state))
			} else {
				// nothing changed
			}
		}
	}
	cancelPendingPreview(state)
	cancelPendingSearch(state)
	cancelPath()
	exitPath = cursorTUIPath(state)
	if state.audioCancel != nil {
		state.audioCancel()
		select {
		case <-state.audioStopped:
		case <-time.After(time.Second):
		}
	} else {
		// No active audio worker.
	}
	return nil
}

func handleTUIEvent(state *TUIState, ev TUIEvent, eventChan chan<- TUIEvent) {
	if ev.DoneWorker && state.activeWorkers > 0 {
		state.activeWorkers--
	} else {
		// not a worker completion or already zero
	}
	switch ev.Type {
	case "key":
		dispatchKeyEvent(state, ev.Key, eventChan)
	case "root_loaded":
		if ev.RootTarget != "" {
			state.rootTarget = ev.RootTarget
		} else {
			// keep existing rootTarget
		}
		state.pathRoot = ev.PathRoot
		if ev.PathNodes != nil {
			state.rootNodes = ev.PathNodes
			state.selectedID = ev.NodeID
		} else {
			state.rootNodes = buildTUINodesFromResources(ev.Resources, "")
		}
		state.statusMessage = fmt.Sprintf("Loaded %d root resources", len(state.rootNodes))
		if ev.Error != "" {
			if node := findNodeByID(state.rootNodes, ev.NodeID); node != nil && node.Kind == "error" {
				state.statusMessage = "Could not open path"
			} else {
				state.statusMessage = ev.Error
			}
		}
		state.statusTime = time.Now()
		rebuildFlatList(state)
		triggerPreviewLoad(state, eventChan)
	case "node_loaded":
		node := findNodeByID(state.rootNodes, ev.NodeID)
		if node != nil {
			node.Loading = false
			node.Error = ""
			node.Children = buildTUIChildren(node, ev.Resources)
			node.ViewDriver = ev.ViewDriver
			state.statusMessage = fmt.Sprintf("Expanded %s (%d items)", node.Name, len(node.Children))
			state.statusTime = time.Now()
		} else {
			// node not found
		}
		rebuildFlatList(state)
		triggerPreviewLoad(state, eventChan)
	case "node_failed":
		node := findNodeByID(state.rootNodes, ev.NodeID)
		if node != nil {
			node.Loading = false
			node.Error = ev.Error
			node.Expanded = false
			if getSelectedNode(state) == node {
				triggerPreviewLoad(state, eventChan)
			}
			state.statusMessage = "Failed to expand " + node.Name
			state.statusTime = time.Now()
		} else {
			state.statusMessage = ev.Error
			state.statusTime = time.Now()
		}
		rebuildFlatList(state)
	case "preview_loaded":
		if ev.ReqID == state.previewReqID {
			state.previewLoading = false
			state.previewKind = ev.PreviewKind
			state.previewContent = ev.PreviewText
			state.previewWindow = ev.Window
			if ev.PreviewKind == "sixel" {
				state.previewLines = nil
			} else {
				state.previewLines = strings.Split(ev.PreviewText, "\n")
			}
			state.previewScroll = 0
			if ev.Window.atEnd && splitPreview(state, state.termWidth) {
				cols := state.termWidth - treeColumns(state, state.termWidth) - 1
				state.previewScroll = max(0, len(previewRows(state, cols))-bodyRows(state, state.termWidth))
			}
		} else {
			// stale preview request, ignore
		}
	case "preview_failed":
		if ev.ReqID == state.previewReqID {
			state.previewLoading = false
			state.previewKind = "error"
			state.previewContent = ev.Error
			state.previewLines = strings.Split(ev.Error, "\n")
			state.previewScroll = 0
		} else {
			// stale preview request, ignore
		}
	case "bookmark_done":
		node := findNodeByID(state.rootNodes, ev.NodeID)
		if node != nil {
			node.Bookmarked = ev.Bookmarked
		} else {
			// node no longer present
		}
		state.statusMessage = ev.PreviewText
		state.statusTime = time.Now()
	case "status":
		state.statusMessage = ev.Error
		if ev.Error == "" {
			state.statusMessage = ev.PreviewText
		} else {
			// use error
		}
		state.statusTime = time.Now()
	case "audio_done":
		state.audioCancel()
		state.audioCancel = nil
		state.audioStopped = nil
		state.audioNodeID = ""
		state.statusMessage = ev.PreviewText
		state.statusTime = time.Now()
		if next := state.audioNext; next != nil && state.running {
			state.audioNext = nil
			startTUIAudio(state, next, eventChan)
		}
	case "search_matches":
		if ev.ReqID == state.searchReqID && state.searchActive {
			integrateSearchMatches(state, ev.Matches)
			state.statusMessage = fmt.Sprintf("Speedsearch %q: %d matches from unopened containers (%d scanned)", state.searchQuery, len(ev.Matches), ev.Scanned)
			state.statusTime = time.Now()
			rebuildFlatList(state)
			triggerPreviewLoad(state, eventChan)
		} else {
			// stale search matches
		}
	default:
	}
}

func isTUILaunch(args []string) bool {
	if os.Getenv("DATATREE_TUI") == "1" {
		return true
	} else if len(args) > 0 && filepath.Base(args[0]) == "dt" {
		return true
	} else {
		for _, arg := range args {
			if arg == "-tui" || arg == "--tui" || arg == "-term" || arg == "--term" {
				return true
			} else {
				// not a tui flag
			}
		}
		return false
	}
}

func filterTUICLIArgs(args []string) []string {
	filtered := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "-tui" || arg == "--tui" || arg == "-term" || arg == "--term" {
			continue
		} else {
			filtered = append(filtered, arg)
		}
	}
	return filtered
}

func runTUIMain(args []string) {
	remainingArgs := filterTUICLIArgs(args[1:])
	target, err := prepareTUIPath(filterCLIArgs(remainingArgs))
	if err != nil {
		logRootDirectoryFailure(err)
		return
	} else {
		// target resolved
	}
	store, recoveryErr := openPersistentStore()
	if recoveryErr != nil {
		log.Fatal(recoveryErr)
	} else {
		defer store.stopDrivers()
	}
	savedStore, savedErr := openSavedStateStore()
	if savedErr != nil {
		// bookmarks disabled
	} else {
		store.savedState = savedStore
		if filepath.IsAbs(target.root) {
			_, _ = savedStore.recordRecent(SavedEntryRequest{Label: target.root, URL: "file://" + target.root, Kind: "directory"})
		} else if target.root != "" {
			_, _ = savedStore.recordRecent(SavedEntryRequest{Label: target.root, URL: target.root})
		} else {
			// default location
		}
	}

	tuiErr := RunTUI(store, target)
	if tuiErr == errTUIInterrupted {
		// The terminal is restored. Waiting for a busy driver here can block indefinitely.
		os.Exit(130)
	} else if tuiErr != nil {
		log.Fatalf("TUI exited with error: %v", tuiErr)
	} else {
		// clean exit
	}
}
