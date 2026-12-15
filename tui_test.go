package main

import (
	"bytes"
	"compress/zlib"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/rivo/uniseg"
)

func TestErrorTextWrapsWithoutLosingCharacters(t *testing.T) {
	message := "Access denied while listing s3://reports/" + strings.Repeat("報告e\u0301", 30) + "|end"
	for _, width := range []int{9, 31, 41, 80, 143} {
		lines := wrapMessage(message, width)
		if strings.Join(lines, "") != message {
			t.Fatalf("width %d changed %q to %q", width, message, lines)
		}
		for _, line := range lines {
			if uniseg.StringWidth(line) > width || strings.HasPrefix(line, "\u0301") {
				t.Fatalf("invalid line at width %d: %q", width, line)
			}
		}
	}
	lines := wrapMessage("first\r\n\nnext\tfield\x1b[2J", 40)
	if strings.Join(lines, "\n") != "first\n\nnext    field\\x1b[2J" {
		t.Fatalf("unexpected terminal control handling: %q", lines)
	}
}

func TestErrorSelectionAndResize(t *testing.T) {
	state := newTUIState(nil, "test", 100, 10, false)
	message := "Error reading object\n" + strings.Repeat("a", 900) + "\nEND-OF-ERROR"
	state.rootNodes = buildTUINodesFromResources([]Resource{{Name: "first", Kind: "kv"}, {Name: message, Kind: "error"}}, "")
	rebuildFlatList(state)
	moveCursor(state, 1, nil)
	if state.previewLoading || state.previewPending || state.previewContent != message {
		t.Fatalf("expected the selected error immediately, got %q", state.previewContent)
	}
	for _, width := range []int{100, 37, 80} {
		state.termWidth = width
		rows := treeRows(state, treeColumns(state, width), 7, 1)
		if len(rows) != 2 || !strings.Contains(rows[1], "Error") || strings.Contains(rows[1], "reading object") {
			t.Fatalf("expected one short error title at width %d, got %q", width, rows)
		}
		scrollPreview(state, -10000)
		if screen := renderScreen(state); !strings.Contains(screen, "Error reading object") || strings.Contains(screen, "\n") {
			t.Fatalf("missing error start or unpositioned newline at width %d: %q", width, screen)
		}
		scrollPreview(state, 10000)
		if screen := renderScreen(state); !strings.Contains(screen, "END-OF-ERROR") {
			t.Fatalf("missing final line after scrolling at width %d: %q", width, screen)
		}
	}
}

func TestCtrlCQuitsEvenInsideEscapeSequences(t *testing.T) {
	for _, input := range []string{"\x03", "\x1b\x03", "\x1b[\x03", "/some text\x03more"} {
		keys := parseTerminalInput([]byte(input))
		if len(keys) != 1 || keys[0].Type != KeyCtrlC {
			t.Fatalf("expected only quit for %q, got %v", input, keys)
		}
	}
}

func TestFailedExpansionAndStatusWrap(t *testing.T) {
	state := newTUIState(nil, "test", 42, 10, false)
	state.rootNodes = []*TUINode{{ID: "bucket", Kind: "aws", Name: "reports", Expanded: true}}
	rebuildFlatList(state)
	message := strings.Repeat("long-path/", 55) + "\nAccessDenied"
	handleTUIEvent(state, TUIEvent{Type: "node_failed", NodeID: "bucket", Error: message}, nil)
	if state.previewContent != message || state.rootNodes[0].Expanded {
		t.Fatalf("expected a retryable failure, got %q", state.previewContent)
	}
	screen := renderScreen(state)
	if !strings.Contains(screen, "Failed to expand reports") {
		t.Fatalf("missing task in wrapped status: %q", screen)
	}
	for range 4 {
		handleNormalModeKey(state, TUIKey{Type: KeyRune, Rune: ']'}, nil)
	}
	if screen = renderScreen(state); !strings.Contains(screen, "AccessDenied") {
		t.Fatalf("missing cause in wrapped status: %q", screen)
	}
}

func TestTUICursorPathEncoding(t *testing.T) {
	state := newTUIState(nil, "test", 80, 24, false)
	state.pathRoot = filepath.Join(string(filepath.Separator), "root #")
	parent := &TUINode{ID: "parent", Name: "example.zip", ViewDriver: "zip_driver", Expanded: true}
	first := &TUINode{ID: "first", Name: "folder/a\n #?.txt", ParentID: parent.ID}
	second := &TUINode{ID: "second", Name: first.Name, ParentID: parent.ID}
	parent.Children = []*TUINode{first, second}
	state.rootNodes = []*TUINode{parent}
	state.selectedID = second.ID
	rebuildFlatList(state)
	path := cursorTUIPath(state)
	target, err := prepareTUIPath([]string{path})
	if err != nil || strings.Contains(path, "\n") || target.root != state.pathRoot || len(target.steps) != 2 {
		t.Fatalf("cannot round-trip %q: %+v, %v", path, target, err)
	}
	if target.steps[0].driver != "zip_driver" || target.steps[1].name != first.Name || target.steps[1].nth != 1 {
		t.Fatalf("path lost filter, escaped name, or duplicate identity: %+v", target.steps)
	}
}

func TestTUIPlainArchivePathMatching(t *testing.T) {
	node := &TUINode{Name: "folder/note.txt"}
	match, count := matchTUIPathStep([]*TUINode{node}, tuiPlainSteps("folder/note.txt", "/"), true)
	if match != node || count != 2 {
		t.Fatalf("archive member did not match the two path components: %v, %d", match, count)
	}
}

func TestTUIAudioActionNodes(t *testing.T) {
	state := newTUIState(NewStore(), "test", 80, 24, false)
	audio := &TUINode{ID: "sample", Name: "sample.wav", Kind: "audio", Expanded: true, Handle: ChildHandle{Hid: "sample"}}
	audio.Children = buildTUIChildren(audio, []Resource{{Name: "Audio MIME type: audio/wav", Kind: "kv"}})
	if len(audio.Children) != 3 || audio.Children[0].Name != "Play" || audio.Children[1].Name != "Stop" || !audio.Children[0].IsLeaf || !audio.Children[1].IsLeaf {
		t.Fatalf("expected Play, Stop, then metadata: %+v", audio.Children)
	}
	state.rootNodes = []*TUINode{audio}
	state.selectedID = audio.Children[1].ID
	rebuildFlatList(state)
	stops := 0
	state.audioCancel = func() { stops++ }
	state.audioNodeID = "different-file"
	events := make(chan TUIEvent, 1)
	enterOrExpandNode(state, events)
	if stops != 0 {
		t.Fatal("Stop affected a different audio file")
	}
	state.audioNodeID = audio.ID
	enterOrExpandNode(state, events)
	if stops != 1 {
		t.Fatal("Stop did not stop its audio file")
	}
}

func TestS3TreePath(t *testing.T) {
	const root = "s3://reports/"
	const query = "?profile=Reader&region=us-west-2"
	for _, test := range []struct{ key, path string }{
		{"", ""},
		{"runs/Latest%20Run/", "|runs/|Latest Run/"},
		{"runs/Latest%20Run/list%23one.tsv", "|runs/|Latest Run/|list#one.tsv"},
	} {
		path, err := s3TreePath(root + test.key + query)
		want := "aws|Reader|[regions and resources]|us-west-2|[service catalog]|S3 buckets|reports" + test.path
		if err != nil || strings.Join(path, "|") != want {
			t.Fatalf("expected the full tree path %q, got %q: %v", want, path, err)
		}
	}
}

func TestTUIS3PreviewWindows(t *testing.T) {
	state := newTUIState(nil, "test", 90, 23, false)
	if size := previewPageBytes(state); size != 800 {
		t.Fatalf("expected 800 bytes for 40 columns and 20 rows, got %d", size)
	}
	const size = 12910833189
	first := previewWindow{length: 800}
	second := first.adjacent(1, 800, size)
	if second.offset != 800 || second.length != 800 {
		t.Fatalf("expected the next 800 bytes, got %+v", second)
	}
	last := second.adjacent(100000, 800, size)
	if last.offset != size-800 || !last.atEnd || last.adjacent(1, 800, size).length != 0 {
		t.Fatalf("expected End to fetch just the last 800 bytes, got %+v", last)
	}
	text := []byte("abc界def")
	head, prefix := first.completeRunes(text[:5])
	tail := head.adjacent(1, 800, int64(len(text)))
	if string(prefix) != "abc" || string(text[tail.offset:]) != "界def" {
		t.Fatalf("split a UTF-8 character between windows at offset %d", tail.offset)
	}
}

func TestTUICommandCase(t *testing.T) {
	for _, letter := range []func(rune) rune{unicode.ToLower, unicode.ToUpper} {
		state := newTUIState(nil, "test", 96, 20, false)
		state.rootNodes = buildTUINodesFromResources([]Resource{{Name: "one", Kind: "kv"}, {Name: "two", Kind: "kv"}}, "")
		rebuildFlatList(state)
		typeRune := func(r rune) { dispatchKeyEvent(state, TUIKey{Type: KeyRune, Rune: r}, nil) }
		for i, r := range "jkjg" {
			typeRune(letter(r))
			if want := []int{1, 0, 1, 0}[i]; state.cursorIndex != want {
				t.Fatalf("key %c selected row %d, expected %d", letter(r), state.cursorIndex, want)
			}
		}
		typeRune(letter('f'))
		if !state.showFilterPicker {
			t.Fatalf("key %c did not open filters", letter('f'))
		}
		typeRune(letter('q'))
		typeRune(letter('p'))
		if state.showFilterPicker || state.previewPane {
			t.Fatalf("expected %c to close filters and %c to close the preview", letter('q'), letter('p'))
		}
		typeRune(letter('u'))
		for _, r := range "s3://Bucket/QQ.txt" {
			typeRune(r)
		}
		if state.urlPromptText != "s3://Bucket/QQ.txt" {
			t.Fatalf("path case changed to %q", state.urlPromptText)
		}
		dispatchKeyEvent(state, TUIKey{Type: KeyEscape}, nil)
		typeRune('/')
		for _, r := range "Qq" {
			typeRune(r)
		}
		if state.searchQuery != "Qq" {
			t.Fatalf("search case changed to %q", state.searchQuery)
		}
		dispatchKeyEvent(state, TUIKey{Type: KeyEscape}, nil)
		typeRune(letter('q'))
		if state.running {
			t.Fatalf("key %c did not quit", letter('q'))
		}
	}
}

func TestTUIAudioUsesExistingOpenKeys(t *testing.T) {
	for _, tc := range []struct {
		key     rune
		kind    string
		preview bool
		stops   bool
	}{
		{'o', "audio", false, true},
		{'x', "file", true, true},
		{'P', "audio", false, false},
	} {
		state := newTUIState(NewStore(), "test", 80, 24, false)
		state.rootNodes = buildTUINodesFromResources([]Resource{{Name: "sample", Kind: tc.kind, Handle: "audio-test"}}, "")
		rebuildFlatList(state)
		if tc.preview {
			state.previewFocused = true
			state.previewNodeID = state.rootNodes[0].ID
			state.previewKind = "audio"
		}
		stopped := false
		state.audioCancel = func() { stopped = true }
		handleNormalModeKey(state, TUIKey{Type: KeyRune, Rune: tc.key}, make(chan TUIEvent, 1))
		if stopped != tc.stops {
			t.Errorf("key %q stopped audio: got %v, want %v", tc.key, stopped, tc.stops)
		}
	}
}

func TestTUINodeBuildingAndCursorStability(t *testing.T) {
	resources := []Resource{
		{Name: "folder1", Kind: "directory", Size: 1000, Handle: "hdl-f1"},
		{Name: "folder2", Kind: "directory", Size: 2000, Handle: "hdl-f2"},
		{Name: "file1.txt", Kind: "text", Size: 150, Handle: "hdl-t1"},
	}
	state := newTUIState(nil, "test", 80, 24, false)
	state.rootNodes = buildTUINodesFromResources(resources, "")
	rebuildFlatList(state)

	if len(state.flatList) != 3 {
		t.Fatalf("expected 3 flat items, got %d", len(state.flatList))
	} else {
		// correct length
	}

	eventChan := make(chan TUIEvent, 10)

	// Move cursor down to folder2
	moveCursor(state, 1, eventChan)
	if state.cursorIndex != 1 {
		t.Fatalf("expected cursor at 1, got %d", state.cursorIndex)
	} else if state.selectedID != "hdl-f2" {
		t.Fatalf("expected selectedID 'hdl-f2', got %q", state.selectedID)
	} else {
		// cursor moved correctly
	}

	// Expand folder1 above folder2 in background; this inserts children into the tree.
	folder1 := state.rootNodes[0]
	folder1.Expanded = true
	folder1.Children = buildTUINodesFromResources([]Resource{
		{Name: "child1.txt", Kind: "text", Size: 50, Handle: "hdl-c1"},
		{Name: "child2.txt", Kind: "text", Size: 60, Handle: "hdl-c2"},
	}, folder1.ID)

	// Rebuild flat list (as happens when a background load completes)
	rebuildFlatList(state)

	// INVARIANT CHECK: Cursor MUST remain on folder2 ("hdl-f2")!
	if state.selectedID != "hdl-f2" {
		t.Fatalf("INVARIANT VIOLATION: selectedID changed to %q, expected 'hdl-f2'", state.selectedID)
	} else if state.cursorIndex != 3 {
		// index shifted from 1 to 3 because 2 children were inserted above, but cursor tracked folder2!
		t.Fatalf("INVARIANT VIOLATION: cursor index is %d, expected 3 (anchored to folder2)", state.cursorIndex)
	} else {
		// Invariant upheld!
	}
}

func TestTUIMultipleKeys(t *testing.T) {
	resources := []Resource{
		{Name: "docs", Kind: "directory", Size: 500, Handle: "hdl-docs"},
	}
	state := newTUIState(nil, "test", 80, 24, false)
	state.rootNodes = buildTUINodesFromResources(resources, "")
	rebuildFlatList(state)

	eventChan := make(chan TUIEvent, 10)

	// Enter / Right / l / + all expand
	toggleNodeExpansion(state, state.rootNodes[0], eventChan)
	if !state.rootNodes[0].Expanded {
		t.Fatalf("expected docs to be expanded")
	} else {
		// expanded
	}

	// Left / h / Backspace / - all collapse
	collapseCurrentOrParent(state, eventChan)
	if state.rootNodes[0].Expanded {
		t.Fatalf("expected docs to be collapsed")
	} else {
		// collapsed
	}
}

func TestTUISearchFilter(t *testing.T) {
	eventChan := make(chan TUIEvent, 16)
	state := newTUIState(nil, "test", 80, 24, false)

	// Create a folder that is FOLDED (collapsed / non-visible children)
	foldedFolder := &TUINode{
		ID:       "hdl-folder",
		Name:     "collapsed_dir",
		Kind:     "directory",
		Expanded: false, // collapsed, so children are non-visible!
		Children: []*TUINode{
			{
				ID:     "hdl-hidden",
				Name:   "secret_data.json",
				Kind:   "json",
				Size:   123,
				IsLeaf: true,
			},
		},
	}
	state.rootNodes = []*TUINode{foldedFolder}
	rebuildFlatList(state)

	// In collapsed state, secret_data.json is non-visible (flatList has only collapsed_dir)
	if len(state.flatList) != 1 || state.flatList[0].Name != "collapsed_dir" {
		t.Fatalf("expected only collapsed_dir in flatList initially, got %d items", len(state.flatList))
	} else {
		// verified initially collapsed and secret_data is non-visible
	}

	// Speedsearch specifically searches non-visible items inside folded branches!
	applySpeedsearch(state, "secret", eventChan)

	// The collapsed folder MUST be unfolded by speedsearch to reveal the matching non-visible child!
	if !foldedFolder.Expanded {
		t.Fatalf("expected speedsearch to unfold collapsed_dir for matching non-visible child")
	} else if len(state.flatList) != 2 {
		t.Fatalf("expected 2 items in flatList after speedsearch revealed non-visible item, got %d", len(state.flatList))
	} else if state.flatList[1].Name != "secret_data.json" || !state.flatList[1].IsSearchMatch {
		t.Fatalf("expected secret_data.json to be visible and marked as search match")
	} else {
		// non-visible item in folded branch successfully revealed!
	}

	// Test deep search match integration (from unopened containers)
	deepMatch := SearchMatch{
		Path: []SearchPathNode{
			{Name: "unopened.zip", Kind: "archive", Handle: "hdl-zip"},
		},
		Resource: Resource{
			Name:   "deep_report.txt",
			Kind:   "text",
			Size:   456,
			Handle: "hdl-deep",
		},
	}
	integrateSearchMatches(state, []SearchMatch{deepMatch})
	rebuildFlatList(state)

	foundDeep := false
	for _, n := range state.flatList {
		if n.Name == "deep_report.txt" && n.IsSearchMatch {
			foundDeep = true
			break
		} else {
			// keep searching
		}
	}
	if !foundDeep {
		t.Fatalf("expected deep search match from unopened container to be integrated and visible")
	} else {
		// deep match verified
	}

	// Clear speedsearch: folded branches must fold back up, and synthetic items pruned!
	clearSpeedsearch(state)
	if foldedFolder.Expanded {
		t.Fatalf("expected collapsed_dir to fold back up after speedsearch cleared")
	} else if len(state.flatList) != 1 || state.flatList[0].Name != "collapsed_dir" {
		t.Fatalf("expected flatList to return to 1 item (collapsed_dir) after speedsearch cleared, got %d", len(state.flatList))
	} else {
		// pre-search folded state successfully restored!
	}
}

func TestTUIPreviewFormatting(t *testing.T) {
	jsonText := []byte(`{"message":"hello","count":42}`)
	kind, content := formatContentPreview(jsonText, "json", int64(len(jsonText)))
	if kind != "text" {
		t.Fatalf("expected text preview for JSON, got %s", kind)
	} else if !strings.Contains(content, "hello") {
		t.Fatalf("expected 'hello' in preview content, got %s", content)
	} else {
		// formatted JSON
	}

	binaryData := []byte{0x7f, 0x45, 0x4c, 0x46, 0x02, 0x01, 0x01, 0x00, 0x00, 0x00}
	kind, summary := formatContentPreview(binaryData, "binary", 5000)
	if kind != "text" {
		t.Fatalf("expected text summary for binary, got %s", kind)
	} else if !strings.Contains(summary, "Binary data, 4.9 KB (5000 bytes).") {
		t.Fatalf("expected binary size summary, got: %s", summary)
	} else if strings.Contains(summary, "7f 45") || strings.Contains(summary, "00000000") {
		t.Fatalf("expected no hex dump in binary summary, got: %s", summary)
	} else {
		// described in words
	}
}

func TestTUIImageRendering(t *testing.T) {
	// Create small 4x4 test image
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 60), G: uint8(y * 60), B: 128, A: 255})
		}
	}

	// Test half-block ANSI rendering
	hb := renderImageHalfBlock(img, 10, 5)
	if !strings.Contains(hb, "▀") {
		t.Fatalf("expected half-block character ▀ in output, got %s", hb)
	} else {
		// half block output verified
	}

	// Test ASCII ramp rendering
	ascii := renderImageASCII(img, 10, 5)
	if len(ascii) == 0 {
		t.Fatalf("expected non-empty ASCII output")
	} else {
		// ASCII output verified
	}

	// Test Sixel rendering
	sixel, err := renderImageSixel(img, 10, 5)
	if err != nil {
		t.Fatalf("sixel error: %v", err)
	} else if !strings.HasPrefix(sixel, "\x1bPq") || !strings.HasSuffix(sixel, "\x1b\\") {
		t.Fatalf("expected Sixel DCS header and ST terminator, got: %q", sixel)
	} else {
		// Sixel output verified
	}
}

func TestTUISpeedsearchEnterKeepsTreeStateAndView(t *testing.T) {
	eventChan := make(chan TUIEvent, 16)
	state := newTUIState(nil, "test", 100, 30, false)

	foldedFolder := &TUINode{
		ID:       "hdl-folder",
		Name:     "collapsed_dir",
		Kind:     "directory",
		Expanded: false,
		Children: []*TUINode{
			{
				ID:       "hdl-sibling",
				Name:     "other_file.txt",
				Kind:     "text",
				Size:     50,
				ParentID: "hdl-folder",
				IsLeaf:   true,
			},
			{
				ID:       "hdl-hidden",
				Name:     "secret_data.json",
				Kind:     "json",
				Size:     123,
				ParentID: "hdl-folder",
				IsLeaf:   true,
			},
		},
	}
	state.rootNodes = []*TUINode{foldedFolder}
	rebuildFlatList(state)

	// Enter speedsearch mode via '/'
	dispatchKeyEvent(state, TUIKey{Type: KeyRune, Rune: '/'}, eventChan)
	if !state.searchMode {
		t.Fatalf("expected '/' to enter searchMode")
	} else {
		// in searchMode
	}

	// Type "secret"
	for _, r := range "secret" {
		dispatchKeyEvent(state, TUIKey{Type: KeyRune, Rune: r}, eventChan)
	}
	if !foldedFolder.Expanded || len(state.flatList) != 2 {
		t.Fatalf("expected foldedFolder expanded and 2 filtered rows, got expanded=%v len=%d", foldedFolder.Expanded, len(state.flatList))
	} else {
		// unfolded and filtered
	}

	// Navigate down to secret_data.json WHILE in searchMode
	dispatchKeyEvent(state, TUIKey{Type: KeyArrowDown}, eventChan)
	if state.selectedID != "hdl-hidden" {
		t.Fatalf("expected arrow down in searchMode to select hdl-hidden, got %q", state.selectedID)
	} else {
		// selected match in searchMode
	}

	// Press Enter to leave speedsearch AND keep tree state & current selection/view
	dispatchKeyEvent(state, TUIKey{Type: KeyEnter}, eventChan)
	if state.searchMode || state.searchActive || state.searchQuery != "" {
		t.Fatalf("expected Enter to exit searchMode and clear filter, got mode=%v active=%v query=%q", state.searchMode, state.searchActive, state.searchQuery)
	} else if !foldedFolder.Expanded {
		t.Fatalf("expected Enter in speedsearch to KEEP foldedFolder expanded")
	} else if len(state.flatList) != 3 {
		t.Fatalf("expected all 3 items (including sibling) visible after Enter clears filter, got %d", len(state.flatList))
	} else if state.selectedID != "hdl-hidden" || state.flatList[state.cursorIndex].ID != "hdl-hidden" {
		t.Fatalf("expected cursor to remain on hdl-hidden after Enter, got selectedID=%q cursorID=%q", state.selectedID, state.flatList[state.cursorIndex].ID)
	} else {
		// Enter-to-commit speedsearch verified
	}
}

func TestTUIBranchEnterBackspaceAndPreviewFocus(t *testing.T) {
	eventChan := make(chan TUIEvent, 16)
	state := newTUIState(nil, "test", 100, 24, false)
	child := &TUINode{ID: "hdl-child", Name: "child.txt", Kind: "text", ParentID: "hdl-root", IsLeaf: true}
	root := &TUINode{ID: "hdl-root", Name: "dir", Kind: "directory", Expanded: false, Children: []*TUINode{child}}
	state.rootNodes = []*TUINode{root}
	state.previewContent = strings.Repeat("line\n", 40)
	rebuildFlatList(state)

	// Enter expands collapsed branch
	dispatchKeyEvent(state, TUIKey{Type: KeyEnter}, eventChan)
	if !root.Expanded || state.selectedID != "hdl-root" {
		t.Fatalf("expected first Enter to expand root while keeping cursor on root")
	} else {
		// expanded
	}

	// Second Enter / Right enters the already-expanded branch (moves to first child)
	dispatchKeyEvent(state, TUIKey{Type: KeyArrowRight}, eventChan)
	if !root.Expanded || state.selectedID != "hdl-child" {
		t.Fatalf("expected Right on expanded dir to enter first child hdl-child, got expanded=%v selected=%q", root.Expanded, state.selectedID)
	} else {
		// entered child
	}

	// Backspace on leaf jumps back to parent
	dispatchKeyEvent(state, TUIKey{Type: KeyBackspace}, eventChan)
	if state.selectedID != "hdl-root" {
		t.Fatalf("expected Backspace on child to jump to parent hdl-root, got %q", state.selectedID)
	} else {
		// jumped to parent
	}

	// Tab focuses preview pane and arrow down scrolls preview
	dispatchKeyEvent(state, TUIKey{Type: KeyTab}, eventChan)
	if !state.previewFocused {
		t.Fatalf("expected Tab to focus preview pane")
	} else {
		dispatchKeyEvent(state, TUIKey{Type: KeyArrowDown}, eventChan)
		if state.previewScroll != 1 {
			t.Fatalf("expected arrow down in focused preview to scroll to 1, got %d", state.previewScroll)
		} else {
			dispatchKeyEvent(state, TUIKey{Type: KeyEscape}, eventChan)
			if state.previewFocused {
				t.Fatalf("expected Esc to return focus to tree pane")
			} else {
				// preview focus workflow verified
			}
		}
	}
}

func TestTUIAnsiWidthAndSixelScreenRender(t *testing.T) {
	colored := ansiFgBrightGreen + "hello" + ansiReset
	if visibleWidth(colored) != 5 {
		t.Fatalf("expected visibleWidth 5 for colored 'hello', got %d", visibleWidth(colored))
	} else {
		// visibleWidth verified
	}
	trunc := truncateVisible(colored, 3)
	if visibleWidth(trunc) != 3 || !strings.HasSuffix(trunc, ansiReset) {
		t.Fatalf("expected truncated visibleWidth 3 with ansiReset, got width=%d str=%q", visibleWidth(trunc), trunc)
	} else {
		// truncateVisible verified
	}

	state := newTUIState(nil, "test", 100, 24, true)
	child := &TUINode{ID: "hdl-img", Name: "pic.png", Kind: "image", ParentID: "hdl-root", IsLeaf: true}
	root := &TUINode{ID: "hdl-root", Name: "dir", Kind: "directory", Expanded: true, Children: []*TUINode{child}}
	state.rootNodes = []*TUINode{root}
	state.previewKind = "sixel"
	state.previewContent = "\x1bPq#0;2;100;0;0#0~~~\x1b\\"
	rebuildFlatList(state)

	screen := renderScreen(state)
	if !strings.Contains(screen, "\x1bPq#0;2;100;0;0#0~~~\x1b\\") {
		t.Fatalf("expected renderScreen to preserve intact Sixel DCS sequence")
	} else if !strings.Contains(screen, "└─") {
		t.Fatalf("expected renderScreen to include dux tree branch glyph └─")
	} else if strings.Contains(screen, "\n") {
		t.Fatalf("expected renderScreen to use explicit cursor positioning instead of raw newlines (broken when OPOST is off)")
	} else {
		// Sixel, dux glyphs, and raw-mode cursor positioning verified
	}
}

func TestTUIRTFAndPDFAndDirectoryAndLargeImagePreviews(t *testing.T) {
	// 1. RTF plain-text extraction
	rtfSample := []byte(`{\rtf1\ansi\deff0{\fonttbl{\f0 Helvetica;}}{\colortbl;\red0\green0\blue0;}Hello\~World!\par Second line with \u8212? dash and \'e9 accent.\par}`)
	if !isRTFFile("notes.rtf", "text", rtfSample) {
		t.Fatalf("expected notes.rtf to be detected as RTF")
	} else {
		rtfText := formatRTFPreview(rtfSample)
		if !strings.Contains(rtfText, "Hello World!") || !strings.Contains(rtfText, "Second line with — dash and é accent.") || strings.Contains(rtfText, "Helvetica") {
			t.Fatalf("unexpected RTF preview output: %q", rtfText)
		} else {
			// RTF extraction verified
		}
	}

	// 2. PDF metadata + FlateDecode stream text extraction
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	_, _ = zw.Write([]byte("BT /F1 12 Tf (Quarterly Revenue Report) Tj T* (Total: $42,000) Tj ET"))
	_ = zw.Close()
	var pdfBuf bytes.Buffer
	pdfBuf.WriteString("%PDF-1.7\n1 0 obj << /Type /Page >> endobj\n2 0 obj << /Title (Annual Summary) /Author (Ada) /URI (https://example.com/report) >> endobj\n3 0 obj << /Filter /FlateDecode >>\nstream\n")
	pdfBuf.Write(zbuf.Bytes())
	pdfBuf.WriteString("\nendstream\nendobj\n%%EOF\n")
	if !isPDFFile("report.pdf", "pdf", pdfBuf.Bytes()) {
		t.Fatalf("expected report.pdf to be detected as PDF")
	} else {
		pdfOut := formatPDFPreview(pdfBuf.Bytes())
		if !strings.Contains(pdfOut, "PDF 1.7") || !strings.Contains(pdfOut, "Annual Summary") || !strings.Contains(pdfOut, "Quarterly Revenue Report") || !strings.Contains(pdfOut, "https://example.com/report") {
			t.Fatalf("unexpected PDF preview output: %q", pdfOut)
		} else {
			// PDF extraction verified
		}
	}

	// 3. Directory contents list preview
	dirOut := formatDirectoryPreview("project", []Resource{
		{Name: "src", Kind: "directory", Size: 0},
		{Name: "main.go", Kind: "text", Size: 2048},
	})
	if !strings.Contains(dirOut, "Directory: project") || !strings.Contains(dirOut, "src/") || !strings.Contains(dirOut, "main.go") || !strings.Contains(dirOut, "2.0 KB") {
		t.Fatalf("unexpected directory preview output: %q", dirOut)
	} else {
		// directory preview verified
	}

	// 4. PNG & JPEG encoding + decoding + half-block rendering
	img := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 4), G: uint8(y * 5), B: 180, A: 200})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("png encode failed: %v", err)
	} else {
		decPNG, fmtPNG, decErr := decodeImageBytes(pngBuf.Bytes())
		if decErr != nil || fmtPNG != "png" || decPNG.Bounds().Dx() != 64 {
			t.Fatalf("png decode failed: fmt=%q err=%v", fmtPNG, decErr)
		} else {
			// PNG decode verified
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("jpeg encode failed: %v", err)
	} else {
		decJPG, fmtJPG, decErr := decodeImageBytes(jpgBuf.Bytes())
		if decErr != nil || fmtJPG != "jpeg" || decJPG.Bounds().Dx() != 64 {
			t.Fatalf("jpeg decode failed: fmt=%q err=%v", fmtJPG, decErr)
		} else {
			// JPEG decode verified
		}
	}
}
