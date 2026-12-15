package main

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"datahumper/drivers_go/driverlib"
	urldriver "datahumper/drivers_go/url_driver"
)

func parseTerminalInput(buf []byte) []TUIKey {
	if bytes.IndexByte(buf, 0x03) >= 0 {
		return []TUIKey{{Type: KeyCtrlC}}
	}
	keys := make([]TUIKey, 0, 4)
	i := 0
	for i < len(buf) {
		if buf[i] == 0x1b { // Escape sequence
			if i+1 >= len(buf) {
				keys = append(keys, TUIKey{Type: KeyEscape})
				i++
			} else if buf[i+1] == '[' {
				if i+2 >= len(buf) {
					keys = append(keys, TUIKey{Type: KeyEscape})
					i += 2
				} else {
					switch buf[i+2] {
					case 'A':
						keys = append(keys, TUIKey{Type: KeyArrowUp})
						i += 3
					case 'B':
						keys = append(keys, TUIKey{Type: KeyArrowDown})
						i += 3
					case 'C':
						keys = append(keys, TUIKey{Type: KeyArrowRight})
						i += 3
					case 'D':
						keys = append(keys, TUIKey{Type: KeyArrowLeft})
						i += 3
					case 'H':
						keys = append(keys, TUIKey{Type: KeyHome})
						i += 3
					case 'F':
						keys = append(keys, TUIKey{Type: KeyEnd})
						i += 3
					case 'Z':
						keys = append(keys, TUIKey{Type: KeyShiftTab})
						i += 3
					case '1', '2', '3', '4', '5', '6':
						if i+3 < len(buf) && buf[i+3] == '~' {
							switch buf[i+2] {
							case '1':
								keys = append(keys, TUIKey{Type: KeyHome})
							case '4':
								keys = append(keys, TUIKey{Type: KeyEnd})
							case '5':
								keys = append(keys, TUIKey{Type: KeyPageUp})
							case '6':
								keys = append(keys, TUIKey{Type: KeyPageDown})
							default:
							}
							i += 4
						} else {
							keys = append(keys, TUIKey{Type: KeyEscape})
							i += 3
						}
					default:
						keys = append(keys, TUIKey{Type: KeyEscape})
						i += 3
					}
				}
			} else if buf[i+1] == 'O' && i+2 < len(buf) && buf[i+2] == 'P' {
				keys = append(keys, TUIKey{Type: KeyF1})
				i += 3
			} else {
				// Alt + key
				keys = append(keys, TUIKey{Type: KeyRune, Rune: rune(buf[i+1]), Alt: true})
				i += 2
			}
		} else {
			switch buf[i] {
			case '\r', '\n':
				keys = append(keys, TUIKey{Type: KeyEnter})
			case '\t':
				keys = append(keys, TUIKey{Type: KeyTab})
			case 0x7f, 0x08:
				keys = append(keys, TUIKey{Type: KeyBackspace})
			case 0x04:
				keys = append(keys, TUIKey{Type: KeyCtrlD})
			case 0x06:
				keys = append(keys, TUIKey{Type: KeyCtrlF})
			case 0x02:
				keys = append(keys, TUIKey{Type: KeyCtrlB})
			case 0x0e:
				keys = append(keys, TUIKey{Type: KeyCtrlN})
			case 0x10:
				keys = append(keys, TUIKey{Type: KeyCtrlP})
			case 0x12:
				keys = append(keys, TUIKey{Type: KeyCtrlR})
			case ' ':
				keys = append(keys, TUIKey{Type: KeySpace, Rune: ' '})
			default:
				keys = append(keys, TUIKey{Type: KeyRune, Rune: rune(buf[i])})
			}
			i++
		}
	}
	return keys
}

func dispatchKeyEvent(state *TUIState, key TUIKey, eventChan chan<- TUIEvent) {
	if key.Type == KeyCtrlC {
		state.running = false
		return
	} else if state.showHelp {
		handleHelpKey(state, key)
	} else if state.showFilterPicker {
		handleFilterPickerKey(state, key, eventChan)
	} else if state.urlPromptMode {
		handleURLPromptKey(state, key, eventChan)
	} else if state.searchMode {
		handleSearchModeKey(state, key, eventChan)
	} else {
		handleNormalModeKey(state, key, eventChan)
	}
}

func handleHelpKey(state *TUIState, key TUIKey) {
	if key.Type == KeyEscape || key.Type == KeyEnter || key.Type == KeyF1 || key.Type == KeySpace || (key.Type == KeyRune && (unicode.ToLower(key.Rune) == 'q' || key.Rune == '?')) {
		state.showHelp = false
	} else {
		// ignore other keys while in help
	}
}

func handleFilterPickerKey(state *TUIState, key TUIKey, eventChan chan<- TUIEvent) {
	switch key.Type {
	case KeyArrowUp, KeyCtrlP:
		if state.filterCursor > 0 {
			state.filterCursor--
		} else {
			// at top
		}
	case KeyArrowDown, KeyCtrlN:
		if state.filterCursor+1 < len(state.filterChoices) {
			state.filterCursor++
		} else {
			// at bottom
		}
	case KeyRune:
		key.Rune = unicode.ToLower(key.Rune)
		if key.Rune == 'k' && state.filterCursor > 0 {
			state.filterCursor--
		} else if key.Rune == 'j' && state.filterCursor+1 < len(state.filterChoices) {
			state.filterCursor++
		} else if key.Rune == 'q' {
			state.showFilterPicker = false
		} else {
			// ignore other runes in filter picker
		}
	case KeyEnter:
		if state.filterCursor >= 0 && state.filterCursor < len(state.filterChoices) {
			choice := state.filterChoices[state.filterCursor]
			state.showFilterPicker = false
			node := getSelectedNode(state)
			if node != nil {
				node.Expanded = true
				node.Loading = true
				state.activeWorkers++
				state.statusMessage = fmt.Sprintf("Applying %s to %s...", choice.Driver, node.Name)
				state.statusTime = time.Now()
				startBackgroundExpand(state.store, node, choice.Driver, eventChan)
				rebuildFlatList(state)
			} else {
				// no selected node
			}
		} else {
			state.showFilterPicker = false
		}
	case KeyEscape:
		state.showFilterPicker = false
	default:
	}
}

func handleURLPromptKey(state *TUIState, key TUIKey, eventChan chan<- TUIEvent) {
	switch key.Type {
	case KeyEscape:
		state.urlPromptMode = false
		state.urlPromptText = ""
	case KeyBackspace:
		runes := []rune(state.urlPromptText)
		if len(runes) > 0 {
			state.urlPromptText = string(runes[:len(runes)-1])
		} else {
			// empty
		}
	case KeyEnter:
		target := strings.TrimSpace(state.urlPromptText)
		state.urlPromptMode = false
		state.urlPromptText = ""
		if target != "" {
			state.statusMessage = "Opening " + target + "..."
			state.statusTime = time.Now()
			// trigger load of URL
			handleOpenURL(state, target, eventChan)
		} else {
			// cancelled empty
		}
	case KeyRune, KeySpace:
		state.urlPromptText += string(key.Rune)
	default:
	}
}

func handleSearchModeKey(state *TUIState, key TUIKey, eventChan chan<- TUIEvent) {
	switch key.Type {
	case KeyEscape:
		clearSpeedsearch(state)
		triggerPreviewLoad(state, eventChan)
	case KeyEnter:
		commitSpeedsearch(state)
		triggerPreviewLoad(state, eventChan)
	case KeyArrowUp, KeyCtrlP:
		moveCursor(state, -1, eventChan)
	case KeyArrowDown, KeyCtrlN:
		moveCursor(state, 1, eventChan)
	case KeyPageUp, KeyCtrlB:
		moveCursor(state, -10, eventChan)
	case KeyPageDown, KeyCtrlF:
		moveCursor(state, 10, eventChan)
	case KeyTab:
		jumpToNextSearchMatch(state, 1, eventChan)
	case KeyShiftTab:
		jumpToNextSearchMatch(state, -1, eventChan)
	case KeyBackspace:
		runes := []rune(state.searchQuery)
		if len(runes) > 0 {
			state.searchQuery = string(runes[:len(runes)-1])
			applySpeedsearch(state, state.searchQuery, eventChan)
			triggerPreviewLoad(state, eventChan)
		} else {
			clearSpeedsearch(state)
			triggerPreviewLoad(state, eventChan)
		}
	case KeyRune, KeySpace:
		state.searchQuery += string(key.Rune)
		applySpeedsearch(state, state.searchQuery, eventChan)
		triggerPreviewLoad(state, eventChan)
	default:
	}
}

func handlePreviewFocusedKey(state *TUIState, key TUIKey, eventChan chan<- TUIEvent) {
	switch key.Type {
	case KeyTab, KeyEscape, KeyArrowLeft, KeyBackspace:
		state.previewFocused = false
		state.statusMessage = "Tree pane focused"
		state.statusTime = time.Now()
	case KeyArrowUp, KeyCtrlP:
		scrollPreview(state, -1)
	case KeyArrowDown, KeyCtrlN:
		scrollPreview(state, 1)
	case KeyPageUp, KeyCtrlB:
		scrollPreview(state, -10)
	case KeyPageDown, KeyCtrlF:
		scrollPreview(state, 10)
	case KeyHome:
		scrollPreview(state, -100000)
	case KeyEnd:
		scrollPreview(state, 100000)
	case KeyF1:
		state.showHelp = true
	case KeyRune:
		switch unicode.ToLower(key.Rune) {
		case 'j':
			scrollPreview(state, 1)
		case 'k':
			scrollPreview(state, -1)
		case 'g':
			scrollPreview(state, -100000)
		case ']':
			scrollMessage(state, 5)
		case '[':
			scrollMessage(state, -5)
		case 'h':
			state.previewFocused = false
			state.statusMessage = "Tree pane focused"
			state.statusTime = time.Now()
		case 'o', 'x':
			handleOpenSelected(state, eventChan)
		case 'v', 'p':
			state.previewFocused = false
			state.previewPane = false
		case '?':
			state.showHelp = true
		case 'q':
			state.running = false
		default:
		}
	default:
	}
}

func handleNormalModeKey(state *TUIState, key TUIKey, eventChan chan<- TUIEvent) {
	if state.previewFocused {
		handlePreviewFocusedKey(state, key, eventChan)
		return
	} else {
		// tree pane focused
	}
	switch key.Type {
	case KeyArrowUp:
		moveCursor(state, -1, eventChan)
	case KeyArrowDown:
		moveCursor(state, 1, eventChan)
	case KeyArrowLeft, KeyBackspace:
		collapseCurrentOrParent(state, eventChan)
	case KeyArrowRight, KeyEnter:
		enterOrExpandNode(state, eventChan)
	case KeySpace:
		node := getSelectedNode(state)
		toggleNodeExpansion(state, node, eventChan)
	case KeyTab:
		if !state.previewPane {
			state.previewPane = true
			triggerPreviewLoad(state, eventChan)
		} else {
			// preview already visible
		}
		state.previewFocused = true
		state.statusMessage = "Preview pane focused (Tab/Esc to return)"
		state.statusTime = time.Now()
	case KeyPageUp, KeyCtrlB:
		moveCursor(state, -10, eventChan)
	case KeyPageDown, KeyCtrlF:
		moveCursor(state, 10, eventChan)
	case KeyHome:
		moveCursor(state, -100000, eventChan)
	case KeyEnd:
		moveCursor(state, 100000, eventChan)
	case KeyCtrlN:
		moveCursor(state, 1, eventChan)
	case KeyCtrlP:
		moveCursor(state, -1, eventChan)
	case KeyCtrlR:
		reloadCurrentNode(state, eventChan)
	case KeyF1:
		state.showHelp = true
	case KeyEscape:
		if state.searchActive {
			clearSpeedsearch(state)
			triggerPreviewLoad(state, eventChan)
		} else {
			// no search active
		}
	case KeyRune:
		handleNormalRune(state, key.Rune, eventChan)
	default:
	}
}

func handleNormalRune(state *TUIState, r rune, eventChan chan<- TUIEvent) {
	switch unicode.ToLower(r) {
	case 'j':
		moveCursor(state, 1, eventChan)
	case 'k':
		moveCursor(state, -1, eventChan)
	case 'h':
		collapseCurrentOrParent(state, eventChan)
	case 'l':
		enterOrExpandNode(state, eventChan)
	case '+':
		node := getSelectedNode(state)
		expandNodeOnly(state, node, eventChan)
	case '-':
		collapseCurrentOrParent(state, eventChan)
	case 'g':
		moveCursor(state, -100000, eventChan)
	case 'q':
		state.running = false
	case '?':
		state.showHelp = true
	case '/':
		state.searchMode = true
		if !state.searchActive {
			state.searchQuery = ""
			snapshotPreSearchState(state.rootNodes)
		} else {
			// resume editing active speedsearch
		}
	case 'v', 'p':
		state.previewPane = !state.previewPane
		if !state.previewPane {
			state.previewFocused = false
		} else {
			triggerPreviewLoad(state, eventChan)
		}
	case 'o', 'x':
		handleOpenSelected(state, eventChan)
	case 'b':
		handleToggleBookmark(state, eventChan)
	case 'f':
		openFilterPicker(state)
	case 'u':
		state.urlPromptMode = true
		state.urlPromptText = ""
	case 'r':
		reloadCurrentNode(state, eventChan)
	case ']':
		scrollMessage(state, 5)
	case '[':
		scrollMessage(state, -5)
	default:
	}
}

func handleOpenSelected(state *TUIState, eventChan chan<- TUIEvent) {
	node := getSelectedNode(state)
	if node == nil || state.store == nil || isTUIAudioAction(node) {
		return
	} else if node.Kind == "audio" || (!state.previewLoading && state.previewNodeID == node.ID && state.previewKind == "audio") {
		toggleTUIAudio(state, node, eventChan)
	} else {
		state.activeWorkers++
		state.statusMessage = fmt.Sprintf("Opening %s in external viewer...", node.Name)
		state.statusTime = time.Now()
		startBackgroundExternalViewer(state.store, node, eventChan)
	}
}

func handleToggleBookmark(state *TUIState, eventChan chan<- TUIEvent) {
	node := getSelectedNode(state)
	if node == nil || isTUIAudioAction(node) {
		return
	} else if state.store == nil || state.store.savedState == nil {
		state.statusMessage = "Bookmarks disabled (no saved state store)"
		state.statusTime = time.Now()
	} else {
		add := !node.Bookmarked
		targetURL := buildNodeDisplayPath(state, node)
		state.activeWorkers++
		state.statusMessage = fmt.Sprintf("Updating bookmark for %s...", node.Name)
		state.statusTime = time.Now()
		startBackgroundToggleBookmark(state.store, node.ID, node.Name, node.Kind, targetURL, add, eventChan)
	}
}

func openFilterPicker(state *TUIState) {
	if isTUIAudioAction(getSelectedNode(state)) {
		return
	}
	filters := driverlib.FilterCatalog()
	state.filterChoices = filters
	state.filterCursor = 0
	state.showFilterPicker = true
}

func reloadCurrentNode(state *TUIState, eventChan chan<- TUIEvent) {
	node := getSelectedNode(state)
	if node == nil || isTUIAudioAction(node) {
		return
	} else {
		node.Loading = true
		node.Children = make([]*TUINode, 0)
		state.activeWorkers++
		state.statusMessage = "Reloading " + node.Name + "..."
		state.statusTime = time.Now()
		startBackgroundExpand(state.store, node, "", eventChan)
		rebuildFlatList(state)
	}
}

func handleOpenURL(state *TUIState, rawURL string, eventChan chan<- TUIEvent) {
	if state.store == nil {
		return
	} else if isS3URL(rawURL) {
		state.activeWorkers++
		target := tuiStartPath{root: rawURL, plain: true}
		clearSpeedsearch(state)
		if matchTUINode(state.rootNodes, "aws", 0) != nil {
			target.roots = copyTUITree(state.rootNodes)
		}
		startBackgroundTUIPath(context.Background(), state.store, target, eventChan)
		return
	} else {
		// proceed in background
	}
	state.activeWorkers++
	go func(store *Store, target string) {
		defer func() {
			if r := recover(); r != nil {
				eventChan <- TUIEvent{
					Type:       "status",
					Error:      fmt.Sprintf("URL open panic: %v", r),
					DoneWorker: true,
				}
			} else {
				// normal exit
			}
		}()
		lower := strings.ToLower(strings.TrimSpace(target))
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			parsed, urlErr := urldriver.ValidateURL(target)
			if urlErr != nil {
				eventChan <- TUIEvent{
					Type:       "status",
					Error:      fmt.Sprintf("Invalid URL %q: %v", target, urlErr),
					DoneWorker: true,
				}
				return
			} else {
				fetched, fetchErr := urldriver.FetchURL(parsed.String(), store.maxUploadBytes, urldriver.ResolveTimeout())
				if fetchErr != nil {
					eventChan <- TUIEvent{
						Type:       "status",
						Error:      fmt.Sprintf("Fetch failed: %v", fetchErr),
						DoneWorker: true,
					}
					return
				} else {
					resID, putErr := store.putBlob(fetched.Body)
					if putErr != nil {
						eventChan <- TUIEvent{
							Type:       "status",
							Error:      fmt.Sprintf("Store blob failed: %v", putErr),
							DoneWorker: true,
						}
						return
					} else {
						driver, _ := selectOpenURLDriver("auto_driver", fetched.Kind)
						resources, loadErr := store.loadDriverForBlob(driver, resID)
						if loadErr != nil {
							eventChan <- TUIEvent{
								Type:       "status",
								Error:      fmt.Sprintf("Load driver %s failed: %v", driver, loadErr),
								DoneWorker: true,
							}
						} else {
							eventChan <- TUIEvent{
								Type:       "root_loaded",
								Resources:  resources,
								RootTarget: fetched.FinalURL,
								PathRoot:   fetched.FinalURL,
								DoneWorker: true,
							}
						}
					}
				}
			}
		} else {
			rootDir, rootURL, resErr := resolveRootTarget([]string{target})
			if resErr != nil {
				eventChan <- TUIEvent{
					Type:       "status",
					Error:      fmt.Sprintf("Cannot open %q: %v", target, resErr),
					DoneWorker: true,
				}
				return
			} else {
				store.rootDirectory = rootDir
				store.rootURL = rootURL
				resources, loadErr := store.loadRootDriver()
				if loadErr != nil {
					eventChan <- TUIEvent{
						Type:       "status",
						Error:      fmt.Sprintf("Failed to open %q: %v", target, loadErr),
						DoneWorker: true,
					}
				} else {
					displayTarget := rootURL
					if displayTarget == "" {
						displayTarget = rootDir
					} else {
						// use rootURL
					}
					eventChan <- TUIEvent{
						Type:       "root_loaded",
						Resources:  resources,
						RootTarget: displayTarget,
						PathRoot:   rootDir,
						DoneWorker: true,
					}
				}
			}
		}
	}(state.store, rawURL)
}
