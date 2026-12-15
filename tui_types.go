package main

import (
	"context"
	"time"

	"datahumper/drivers_go/driverlib"
)

type KeyType int

const (
	KeyNone KeyType = iota
	KeyArrowUp
	KeyArrowDown
	KeyArrowLeft
	KeyArrowRight
	KeyEnter
	KeyEscape
	KeySpace
	KeyBackspace
	KeyPageUp
	KeyPageDown
	KeyHome
	KeyEnd
	KeyTab
	KeyShiftTab
	KeyRune
	KeyCtrlC
	KeyCtrlD
	KeyCtrlF
	KeyCtrlB
	KeyCtrlU
	KeyCtrlN
	KeyCtrlP
	KeyCtrlR
	KeyF1
)

type TUIKey struct {
	Type KeyType
	Rune rune
	Alt  bool
}

type TUINode struct {
	ID                string
	Name              string
	Kind              string
	Size              int64
	Handle            ChildHandle
	Depth             int
	Expanded          bool
	Loading           bool
	Error             string
	ParentID          string
	Children          []*TUINode
	ViewDriver        string
	IsLeaf            bool
	Bookmarked        bool
	PreSearchExpanded bool
	IsSearchMatch     bool
	IsSearchSynthetic bool
}

type previewWindow struct {
	offset int64
	length int64
	atEnd  bool
}

type TUIEvent struct {
	Type        string
	NodeID      string
	Key         TUIKey
	Resources   []Resource
	Data        []byte
	PreviewKind string
	PreviewText string
	Window      previewWindow
	Error       string
	ReqID       int64
	Width       int
	Height      int
	Matches     []SearchMatch
	Scanned     int
	DoneWorker  bool
	RootTarget  string
	PathRoot    string
	PathNodes   []*TUINode
	ViewDriver  string
	BookmarkID  string
	Bookmarked  bool
}

type TUIState struct {
	store            *Store
	rootTarget       string
	pathRoot         string
	rootNodes        []*TUINode
	flatList         []*TUINode
	selectedID       string
	cursorIndex      int
	scrollOffset     int
	previewPane      bool
	previewFocused   bool
	previewLoading   bool
	previewPending   bool
	previewDueAt     time.Time
	previewCancel    context.CancelFunc
	audioCancel      context.CancelFunc
	audioStopped     chan struct{}
	audioNodeID      string
	audioNext        *TUINode
	previewNodeID    string
	previewContent   string
	previewSixel     string
	previewKind      string
	previewLines     []string
	previewScroll    int
	previewWindow    previewWindow
	nextWindow       previewWindow
	previewReqID     int64
	searchMode       bool
	searchActive     bool
	searchReqID      int64
	searchQuery      string
	searchMatches    []string
	searchMatchIdx   int
	searchCancel     context.CancelFunc
	statusMessage    string
	statusScroll     int
	statusScrollText string
	statusTime       time.Time
	activeWorkers    int
	spinnerIndex     int
	showHelp         bool
	showFilterPicker bool
	filterChoices    []driverlib.FilterInfo
	filterCursor     int
	urlPromptMode    bool
	urlPromptText    string
	termWidth        int
	termHeight       int
	running          bool
	sixelSupported   bool
}

func newTUIState(store *Store, rootTarget string, width int, height int, sixel bool) *TUIState {
	return &TUIState{
		store:            store,
		rootTarget:       rootTarget,
		rootNodes:        make([]*TUINode, 0),
		flatList:         make([]*TUINode, 0),
		selectedID:       "",
		cursorIndex:      0,
		scrollOffset:     0,
		previewPane:      true,
		previewLoading:   false,
		previewReqID:     0,
		searchMode:       false,
		searchQuery:      "",
		searchMatches:    make([]string, 0),
		searchMatchIdx:   0,
		statusMessage:    "Ready",
		statusTime:       time.Now(),
		activeWorkers:    0,
		spinnerIndex:     0,
		showHelp:         false,
		showFilterPicker: false,
		filterChoices:    make([]driverlib.FilterInfo, 0),
		filterCursor:     0,
		urlPromptMode:    false,
		urlPromptText:    "",
		termWidth:        width,
		termHeight:       height,
		running:          true,
		sixelSupported:   sixel,
	}
}
