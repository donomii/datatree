package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func resolveLocalFilePath(store *Store, handle ChildHandle) (string, bool) {
	if store == nil || handle.Hid == "" {
		return "", false
	} else {
		live, err := store.resolveHandle(handle.Hid)
		if err != nil || !filepath.IsAbs(live.ChildName) {
			return "", false
		} else {
			info, statErr := os.Stat(live.ChildName)
			if statErr != nil || !info.Mode().IsRegular() {
				return "", false
			} else {
				return live.ChildName, true
			}
		}
	}
}

func readFileCancellable(ctx context.Context, path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	} else {
		defer f.Close()
		var out bytes.Buffer
		chunk := make([]byte, 64*1024)
		for {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			} else {
				toRead := len(chunk)
				if maxBytes > 0 {
					remaining := maxBytes - int64(out.Len())
					if remaining <= 0 {
						return out.Bytes(), nil
					} else if int64(toRead) > remaining {
						toRead = int(remaining)
					} else {
						// full chunk fits
					}
				} else {
					// unlimited read
				}
				n, readErr := f.Read(chunk[:toRead])
				if n > 0 {
					out.Write(chunk[:n])
				} else {
					// 0 bytes read
				}
				if readErr == io.EOF {
					return out.Bytes(), nil
				} else if readErr != nil {
					return nil, readErr
				} else {
					// continue reading
				}
			}
		}
	}
}

func isImageKind(kind string, name string) bool {
	lowerName := strings.ToLower(name)
	lowerKind := strings.ToLower(kind)
	if strings.Contains(lowerKind, "image") || lowerKind == "png" || lowerKind == "jpeg" || lowerKind == "jpg" || lowerKind == "gif" || lowerKind == "webp" || lowerKind == "bmp" || lowerKind == "tiff" || lowerKind == "heic" {
		return true
	} else if strings.HasSuffix(lowerName, ".png") || strings.HasSuffix(lowerName, ".jpg") || strings.HasSuffix(lowerName, ".jpeg") || strings.HasSuffix(lowerName, ".gif") || strings.HasSuffix(lowerName, ".bmp") || strings.HasSuffix(lowerName, ".webp") || strings.HasSuffix(lowerName, ".tif") || strings.HasSuffix(lowerName, ".tiff") || strings.HasSuffix(lowerName, ".heic") || strings.HasSuffix(lowerName, ".heif") || strings.HasSuffix(lowerName, ".ico") {
		return true
	} else {
		return false
	}
}

func startBackgroundExpand(store *Store, node *TUINode, driverOverride string, eventChan chan<- TUIEvent) {
	go func(n *TUINode, drv string) {
		defer func() {
			if r := recover(); r != nil {
				eventChan <- TUIEvent{
					Type:       "node_failed",
					NodeID:     n.ID,
					Error:      fmt.Sprintf("internal panic expanding node: %v", r),
					DoneWorker: true,
				}
			} else {
				// normal exit
			}
		}()

		driver := drv
		if driver == "" {
			var expandable bool
			driver, expandable = driverForKind(n.Kind)
			if !expandable {
				eventChan <- TUIEvent{
					Type:       "node_loaded",
					NodeID:     n.ID,
					Resources:  make([]Resource, 0),
					DoneWorker: true,
				}
				return
			} else {
				// driver resolved
			}
		} else {
			// use override driver
		}

		resources, err := store.loadDriverForHandle(driver, n.Handle)
		if err != nil {
			eventChan <- TUIEvent{
				Type:       "node_failed",
				NodeID:     n.ID,
				Error:      err.Error(),
				DoneWorker: true,
			}
		} else {
			eventChan <- TUIEvent{
				Type:       "node_loaded",
				NodeID:     n.ID,
				Resources:  resources,
				ViewDriver: drv,
				DoneWorker: true,
			}
		}
	}(node, driverOverride)
}

func startBackgroundPreview(ctx context.Context, store *Store, node *TUINode, reqID int64, sixel bool, maxCols int, maxRows int, window previewWindow, eventChan chan<- TUIEvent) {
	go func(previewCtx context.Context, n *TUINode, rID int64) {
		defer func() {
			if r := recover(); r != nil {
				eventChan <- TUIEvent{
					Type:   "preview_failed",
					ReqID:  rID,
					NodeID: n.ID,
					Error:  fmt.Sprintf("internal panic loading preview: %v", r),
				}
			} else {
				// normal exit
			}
		}()

		if previewCtx.Err() != nil {
			return
		} else {
			// context still active
		}

		if message := nodeMessage(n); message != "" {
			eventChan <- TUIEvent{Type: "preview_loaded", ReqID: rID, NodeID: n.ID, PreviewKind: "error", PreviewText: message}
			return
		} else if isTUIAudioAction(n) {
			eventChan <- TUIEvent{Type: "preview_loaded", ReqID: rID, NodeID: n.ID, PreviewKind: "text", PreviewText: n.Name}
			return
		} else if n.Kind == "directory" || isMountStateKind(n.Kind) {
			listDriver, _ := driverForKind(n.Kind)
			var resources []Resource
			if len(n.Children) > 0 {
				resources = make([]Resource, 0, len(n.Children))
				for _, child := range n.Children {
					resources = append(resources, Resource{
						Name:   child.Name,
						Kind:   child.Kind,
						Size:   child.Size,
						Handle: child.Handle.Hid,
					})
				}
			} else if store != nil {
				loaded, loadErr := store.loadDriverForHandle(listDriver, n.Handle)
				if loadErr != nil {
					eventChan <- TUIEvent{
						Type:   "preview_failed",
						ReqID:  rID,
						NodeID: n.ID,
						Error:  fmt.Sprintf("cannot list %s: %v", n.Name, loadErr),
					}
					return
				} else {
					resources = loaded
				}
			} else {
				resources = make([]Resource, 0)
			}
			eventChan <- TUIEvent{
				Type:        "preview_loaded",
				ReqID:       rID,
				NodeID:      n.ID,
				PreviewKind: "directory",
				PreviewText: formatDirectoryPreview(n.Name, resources),
			}
			return
		} else if n.Handle.Hid == "" && n.Size <= 0 && len(n.Children) > 0 {
			// Container without raw bytes
			resources := make([]Resource, 0, len(n.Children))
			for _, child := range n.Children {
				resources = append(resources, Resource{Name: child.Name, Kind: child.Kind, Size: child.Size})
			}
			eventChan <- TUIEvent{
				Type:        "preview_loaded",
				ReqID:       rID,
				NodeID:      n.ID,
				PreviewKind: "directory",
				PreviewText: formatDirectoryPreview(n.Name, resources),
			}
			return
		} else {
			// Fetch raw bytes from driver handle
		}

		readLimit := int64(maxPreviewTextBytes)
		lowerName := strings.ToLower(n.Name)
		lowerKind := strings.ToLower(n.Kind)
		if isImageKind(n.Kind, n.Name) || strings.HasSuffix(lowerName, ".pdf") || strings.Contains(lowerKind, "pdf") || strings.HasSuffix(lowerName, ".rtf") || strings.Contains(lowerKind, "rtf") {
			readLimit = -1
		} else {
			// text/hex preview slice
		}

		var data []byte
		var err error
		remote := isS3Preview(store, n)
		if remote {
			if n.Size >= 0 {
				window.length = min(window.length, max(0, n.Size-window.offset))
			}
			if window.length > 0 {
				data, err = store.serveChildRange(n.Handle, window.offset, window.length)
				if err == nil && n.Size >= 0 && int64(len(data)) != window.length {
					err = fmt.Errorf("expected %d bytes at offset %d in a %d-byte S3 object, received %d", window.length, window.offset, n.Size, len(data))
				}
			}
		} else if localPath, ok := resolveLocalFilePath(store, n.Handle); ok {
			data, err = readFileCancellable(previewCtx, localPath, readLimit)
		} else if store != nil {
			data, err = store.serveChildRange(n.Handle, 0, readLimit)
		} else {
			err = fmt.Errorf("no store available")
		}
		if previewCtx.Err() != nil {
			return
		} else {
			// context still active
		}
		if err != nil {
			if len(n.Children) > 0 {
				resources := make([]Resource, 0, len(n.Children))
				for _, child := range n.Children {
					resources = append(resources, Resource{Name: child.Name, Kind: child.Kind, Size: child.Size})
				}
				eventChan <- TUIEvent{
					Type:        "preview_loaded",
					ReqID:       rID,
					NodeID:      n.ID,
					PreviewKind: "text",
					PreviewText: formatDirectoryPreview(n.Name, resources),
				}
			} else {
				eventChan <- TUIEvent{
					Type:   "preview_failed",
					ReqID:  rID,
					NodeID: n.ID,
					Error:  fmt.Sprintf("cannot read resource bytes: %v", err),
				}
			}
			return
		} else {
			// Data successfully read
		}

		if remote && len(data) > 0 && (window.offset > 0 || n.Size < 0 || int64(len(data)) < n.Size) {
			window, data = window.completeRunes(data)
			kind, text := "range", string(data)
			if !isPlausiblyText(data) {
				kind, text = formatContentPreview(data, n.Kind, n.Size)
			}
			eventChan <- TUIEvent{Type: "preview_loaded", ReqID: rID, NodeID: n.ID, PreviewKind: kind, PreviewText: text, Window: window}
			return
		}
		if isImageKind(n.Kind, n.Name) {
			img, imgFmt, decodeErr := decodeImageBytesWithContext(previewCtx, data)
			if previewCtx.Err() != nil {
				return
			} else if decodeErr == nil {
				if sixel {
					sixelData, sixelErr := renderImageSixel(img, maxCols, maxRows)
					if sixelErr == nil {
						eventChan <- TUIEvent{
							Type:        "preview_loaded",
							ReqID:       rID,
							NodeID:      n.ID,
							Data:        data,
							PreviewKind: "sixel",
							PreviewText: sixelData,
						}
						return
					} else {
						// fallback to half-block
					}
				} else {
					// sixel not enabled
				}
				imgRows := maxRows - 1
				if imgRows < 4 {
					imgRows = 4
				} else {
					// valid imgRows
				}
				bounds := img.Bounds()
				header := fmt.Sprintf("%s%s %dx%d (%s)  [o: open viewer]%s\n",
					ansiFgBrightCyan, strings.ToUpper(imgFmt), bounds.Dx(), bounds.Dy(),
					strings.TrimSpace(formatHumanSize(int64(len(data)))), ansiReset)
				halfBlock := header + renderImageHalfBlock(img, maxCols, imgRows)
				eventChan <- TUIEvent{
					Type:        "preview_loaded",
					ReqID:       rID,
					NodeID:      n.ID,
					Data:        data,
					PreviewKind: "halfblock",
					PreviewText: halfBlock,
				}
				return
			} else {
				msg := fmt.Sprintf("Image preview unavailable for %s (%s)\nError: %v\n\nPress 'o' to open in your system image viewer.",
					n.Name, strings.TrimSpace(formatHumanSize(int64(len(data)))), decodeErr)
				eventChan <- TUIEvent{
					Type:        "preview_loaded",
					ReqID:       rID,
					NodeID:      n.ID,
					Data:        data,
					PreviewKind: "text",
					PreviewText: msg,
				}
				return
			}
		} else if isPDFFile(n.Name, n.Kind, data) {
			eventChan <- TUIEvent{
				Type:        "preview_loaded",
				ReqID:       rID,
				NodeID:      n.ID,
				Data:        data,
				PreviewKind: "text",
				PreviewText: formatPDFPreview(data),
			}
			return
		} else if isRTFFile(n.Name, n.Kind, data) {
			eventChan <- TUIEvent{
				Type:        "preview_loaded",
				ReqID:       rID,
				NodeID:      n.ID,
				Data:        data,
				PreviewKind: "text",
				PreviewText: formatRTFPreview(data),
			}
			return
		} else {
			// generic content
		}

		kind, text := formatContentPreview(data, n.Kind, n.Size)
		if previewCtx.Err() != nil {
			return
		} else {
			eventChan <- TUIEvent{
				Type:        "preview_loaded",
				ReqID:       rID,
				NodeID:      n.ID,
				PreviewKind: kind,
				PreviewText: text,
			}
		}
	}(ctx, node, reqID)
}

func startBackgroundTUIPath(ctx context.Context, store *Store, target tuiStartPath, eventChan chan<- TUIEvent) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				eventChan <- TUIEvent{
					Type:       "node_failed",
					Error:      fmt.Sprintf("panic loading root: %v", r),
					DoneWorker: true,
				}
			} else {
				// normal exit
			}
		}()

		resources, err := loadTUIPathRoot(store, &target)
		if err != nil && isS3URL(target.root) {
			nodes := buildTUINodesFromResources([]Resource{{Name: err.Error(), Kind: "error"}}, "")
			eventChan <- TUIEvent{Type: "root_loaded", RootTarget: target.root, PathNodes: nodes, NodeID: nodes[0].ID, Error: err.Error(), DoneWorker: true}
			return
		}
		if err != nil {
			eventChan <- TUIEvent{
				Type:       "node_failed",
				Error:      err.Error(),
				DoneWorker: true,
			}
			return
		}
		nodes := addExplicitTUIFile(store, buildTUINodesFromResources(resources, ""), target)
		selected, err := walkTUIPath(ctx, store, nodes, target)
		result := TUIEvent{Type: "root_loaded", PathRoot: target.root, RootTarget: target.root, PathNodes: nodes, DoneWorker: true}
		if selected != nil {
			result.NodeID = selected.ID
		}
		if err != nil {
			result.Error = err.Error()
		}
		eventChan <- result
	}()
}

func startBackgroundDeepSearch(ctx context.Context, store *Store, query string, reqID int64, eventChan chan<- TUIEvent) {
	go func(searchCtx context.Context, q string, rID int64) {
		defer func() {
			if r := recover(); r != nil {
				eventChan <- TUIEvent{
					Type:       "status",
					Error:      fmt.Sprintf("Deep search panic: %v", r),
					DoneWorker: true,
				}
			} else {
				// normal exit
			}
		}()

		resp := store.searchResources(searchCtx, SearchRequest{
			Query:      q,
			MaxDepth:   defaultSearchMaxDepth,
			MaxResults: defaultSearchMaxResults,
			MaxNodes:   defaultSearchMaxNodes,
		})
		eventChan <- TUIEvent{
			Type:       "search_matches",
			ReqID:      rID,
			Matches:    resp.Matches,
			Scanned:    resp.Scanned,
			DoneWorker: true,
		}
	}(ctx, query, reqID)
}

func startBackgroundExternalViewer(store *Store, node *TUINode, eventChan chan<- TUIEvent) {
	go func(n *TUINode) {
		defer func() {
			if r := recover(); r != nil {
				eventChan <- TUIEvent{
					Type:       "status",
					Error:      fmt.Sprintf("Viewer panic for %s: %v", n.Name, r),
					DoneWorker: true,
				}
			} else {
				// normal exit
			}
		}()
		if localPath, ok := resolveLocalFilePath(store, n.Handle); ok {
			msg, viewErr := launchExternalViewerPath(localPath)
			if viewErr != nil {
				eventChan <- TUIEvent{
					Type:       "status",
					Error:      fmt.Sprintf("Viewer error: %v", viewErr),
					DoneWorker: true,
				}
			} else {
				eventChan <- TUIEvent{
					Type:        "status",
					PreviewText: msg,
					DoneWorker:  true,
				}
			}
			return
		} else {
			// virtual resource: read bytes and open temp file
		}
		data, err := store.serveChildRange(n.Handle, 0, -1)
		if err != nil {
			eventChan <- TUIEvent{
				Type:       "status",
				Error:      fmt.Sprintf("Cannot read %s: %v", n.Name, err),
				DoneWorker: true,
			}
		} else {
			msg, viewErr := launchExternalViewer(n.Name, n.Kind, data)
			if viewErr != nil {
				eventChan <- TUIEvent{
					Type:       "status",
					Error:      fmt.Sprintf("Viewer error: %v", viewErr),
					DoneWorker: true,
				}
			} else {
				eventChan <- TUIEvent{
					Type:        "status",
					PreviewText: msg,
					DoneWorker:  true,
				}
			}
		}
	}(node)
}

func startBackgroundToggleBookmark(store *Store, nodeID string, name string, kind string, targetURL string, add bool, eventChan chan<- TUIEvent) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				eventChan <- TUIEvent{
					Type:       "status",
					Error:      fmt.Sprintf("Bookmark panic: %v", r),
					DoneWorker: true,
				}
			} else {
				// normal exit
			}
		}()
		if add {
			req := SavedEntryRequest{
				Label: name,
				URL:   targetURL,
				Kind:  kind,
			}
			_, _, err := store.savedState.addBookmark(req)
			if err != nil {
				eventChan <- TUIEvent{
					Type:       "status",
					Error:      fmt.Sprintf("Bookmark error: %v", err),
					DoneWorker: true,
				}
			} else {
				eventChan <- TUIEvent{
					Type:        "bookmark_done",
					NodeID:      nodeID,
					Bookmarked:  true,
					PreviewText: fmt.Sprintf("Bookmarked %s", name),
					DoneWorker:  true,
				}
			}
		} else {
			_, _, err := store.savedState.removeBookmark(DeleteBookmarkRequest{URL: targetURL})
			if err != nil {
				eventChan <- TUIEvent{
					Type:       "status",
					Error:      fmt.Sprintf("Remove bookmark error: %v", err),
					DoneWorker: true,
				}
			} else {
				eventChan <- TUIEvent{
					Type:        "bookmark_done",
					NodeID:      nodeID,
					Bookmarked:  false,
					PreviewText: fmt.Sprintf("Removed bookmark %s", name),
					DoneWorker:  true,
				}
			}
		}
	}()
}
