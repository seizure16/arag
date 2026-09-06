// Package app implements the arag terminal user interface.
package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"sort"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/16ur/arag/internal/player"
	"github.com/16ur/arag/internal/webdav"
)

// DirectoryReader lists the contents of a WebDAV directory.
type DirectoryReader interface {
	ReadDir(context.Context, *url.URL) ([]webdav.Entry, error)
}

// WatchedHistory persists opaque identifiers for entries marked as watched.
type WatchedHistory interface {
	IDs() []string
	Set(string, bool) error
}

// Model stores the state of the arag terminal interface.
type Model struct {
	ctx                 context.Context
	cancel              context.CancelFunc
	requestCancel       context.CancelFunc
	requestID           uint64
	connectionCancel    context.CancelFunc
	connectionAttemptID uint64
	client              DirectoryReader
	player              player.Player
	watchedHistory      WatchedHistory
	watchedScope        string
	watchedIDs          map[string]struct{}
	entryWatched        []bool
	savingWatched       bool
	sessionFactory      SessionFactory
	connection          *connectionForm
	connecting          bool
	currentDirectory    *url.URL
	history             []navigationFrame
	entries             []webdav.Entry
	visibleEntries      []int
	selected            int
	listOffset          int
	searching           bool
	searchQuery         string
	watchedFilter       watchedFilter
	targetSelection     int
	loading             bool
	showHelp            bool
	showDetails         bool
	confirmQuit         bool
	pendingOpen         *webdav.Entry
	opening             bool
	notice              string
	noticeIsError       bool
	err                 error
	width               int
	height              int
	darkBackground      bool
}

type entriesLoadedMsg struct {
	requestID uint64
	entries   []webdav.Entry
	selected  int
}

type loadFailedMsg struct {
	requestID uint64
	err       error
}

type navigationFrame struct {
	directory *url.URL
	selected  int
}

type videoOpenedMsg struct{}

type videoOpenFailedMsg struct {
	err error
}

type watchedSavedMsg struct {
	identifier string
	directory  bool
	watched    bool
	err        error
}

// NewModel creates a model that loads the configured WebDAV root.
func NewModel(
	ctx context.Context,
	client DirectoryReader,
	videoPlayer player.Player,
	history WatchedHistory,
	watchedScope string,
) *Model {
	model := newBaseModel(ctx, history)
	model.client = client
	model.player = videoPlayer
	model.watchedScope = watchedScope
	model.loading = true
	return model
}

// NewConnectionModel creates a model that starts with a WebDAV connection
// form and transitions to the browser after authentication succeeds.
func NewConnectionModel(
	ctx context.Context,
	factory SessionFactory,
	defaults ConnectionDefaults,
	history WatchedHistory,
) *Model {
	model := newBaseModel(ctx, history)
	model.sessionFactory = factory
	model.connection = newConnectionForm(defaults, model.darkBackground)
	return model
}

func newBaseModel(ctx context.Context, history WatchedHistory) *Model {
	if ctx == nil {
		ctx = context.Background()
	}
	modelContext, cancel := context.WithCancel(ctx)
	model := &Model{
		ctx:            modelContext,
		cancel:         cancel,
		darkBackground: true,
		watchedHistory: history,
		watchedIDs:     make(map[string]struct{}),
	}
	if history != nil {
		for _, identifier := range history.IDs() {
			model.watchedIDs[identifier] = struct{}{}
		}
	}
	return model
}

// Init detects the terminal theme and starts loading the WebDAV root outside
// the rendering path.
func (m *Model) Init() tea.Cmd {
	if m.connection != nil {
		return tea.Batch(m.connection.init(), tea.RequestBackgroundColor)
	}
	return tea.Batch(m.startLoad(nil, 0), tea.RequestBackgroundColor)
}

// Update handles WebDAV results, terminal resizing, and keyboard input.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case sessionConnectedMsg:
		if m.connection == nil || msg.attemptID != m.connectionAttemptID {
			return m, nil
		}
		m.connection.clearPassword()
		if m.connectionCancel != nil {
			m.connectionCancel()
		}
		m.connection = nil
		m.sessionFactory = nil
		m.connectionCancel = nil
		m.connecting = false
		m.client = msg.session.Client
		m.player = msg.session.Player
		m.watchedScope = msg.session.WatchedScope
		m.entries = sortedEntries(msg.session.Entries)
		m.refreshEntryWatched()
		m.clearSearch()
		m.selected = 0
		m.listOffset = 0
		m.currentDirectory = nil
		m.history = nil
		m.loading = false
		m.err = nil
		m.clearNotice()
	case connectionFailedMsg:
		if m.connection == nil || msg.attemptID != m.connectionAttemptID {
			return m, nil
		}
		if m.connectionCancel != nil {
			m.connectionCancel()
			m.connectionCancel = nil
		}
		m.connecting = false
		m.connection.err = msg.err
		focus := connectionURLControl
		if m.connection.preset == seedhostPreset {
			focus = connectionUsernameControl
		}
		if errors.Is(msg.err, webdav.ErrAuthentication) {
			focus = connectionPasswordControl
		}
		return m, m.connection.focusControl(focus)
	case entriesLoadedMsg:
		if msg.requestID != m.requestID {
			return m, nil
		}
		m.entries = sortedEntries(msg.entries)
		m.refreshEntryWatched()
		m.refreshVisibleEntries()
		m.selected = clampSelection(msg.selected, len(m.visibleEntries))
		m.loading = false
		m.err = nil
		m.finishRequest()
		m.updateListOffset()
	case loadFailedMsg:
		if msg.requestID != m.requestID {
			return m, nil
		}
		m.loading = false
		m.err = msg.err
		m.finishRequest()
	case videoOpenedMsg:
		m.opening = false
		m.notice = "Video sent to the player."
		m.noticeIsError = false
	case videoOpenFailedMsg:
		m.opening = false
		m.notice = playerError(msg.err)
		m.noticeIsError = true
	case watchedSavedMsg:
		m.savingWatched = false
		if msg.err != nil {
			m.notice = "Could not update watched history: " + displayText(msg.err.Error())
			m.noticeIsError = true
			break
		}
		if msg.watched {
			m.watchedIDs[msg.identifier] = struct{}{}
		} else {
			delete(m.watchedIDs, msg.identifier)
		}
		if msg.directory {
			if msg.watched {
				m.notice = "Directory marked as completed."
			} else {
				m.notice = "Directory marked as incomplete."
			}
		} else if msg.watched {
			m.notice = "Video marked as watched."
		} else {
			m.notice = "Video marked as unwatched."
		}
		m.noticeIsError = false
		m.refreshEntryWatched()
		m.refreshVisibleEntries()
		m.selected = clampSelection(m.selected, len(m.visibleEntries))
		m.updateListOffset()
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.updateListOffset()
		if m.connection != nil {
			m.connection.resize(msg.Width)
		}
	case tea.BackgroundColorMsg:
		m.darkBackground = msg.IsDark()
		if m.connection != nil {
			m.connection.applyTheme(newViewTheme(m.darkBackground))
		}
	case tea.KeyPressMsg:
		if m.connection != nil {
			return m.handleConnectionKey(msg)
		}
		return m.handleKey(msg)
	}
	if m.connection != nil {
		return m, m.connection.update(msg)
	}
	return m, nil
}

func (m *Model) startLoad(directory *url.URL, selected int) tea.Cmd {
	if m.requestCancel != nil {
		m.requestCancel()
	}
	requestContext, cancel := context.WithCancel(m.ctx)
	m.requestCancel = cancel
	m.requestID++
	m.targetSelection = selected
	m.listOffset = 0
	m.loading = true
	m.showHelp = false
	m.showDetails = false
	m.clearSearch()
	m.pendingOpen = nil
	m.opening = false
	m.clearNotice()
	m.err = nil

	requestID := m.requestID
	return func() tea.Msg {
		entries, err := m.client.ReadDir(requestContext, directory)
		if err != nil {
			return loadFailedMsg{requestID: requestID, err: err}
		}
		return entriesLoadedMsg{
			requestID: requestID,
			entries:   entries,
			selected:  selected,
		}
	}
}

func (m *Model) finishRequest() {
	if m.requestCancel != nil {
		m.requestCancel()
		m.requestCancel = nil
	}
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keystroke := msg.Keystroke()
	if keystroke == "ctrl+c" {
		m.cancel()
		return m, tea.Quit
	}
	if m.confirmQuit {
		switch keystroke {
		case "enter":
			m.cancel()
			return m, tea.Quit
		case "esc":
			m.confirmQuit = false
		}
		return m, nil
	}
	if m.searching {
		return m.handleSearchKey(msg)
	}
	if keystroke == "q" {
		m.confirmQuit = true
		return m, nil
	}
	if m.showHelp {
		if keystroke == "?" || keystroke == "esc" {
			m.showHelp = false
		}
		return m, nil
	}
	if keystroke == "?" {
		m.showHelp = true
		return m, nil
	}
	if m.pendingOpen != nil {
		switch keystroke {
		case "enter":
			entry := cloneEntry(m.pendingOpen)
			m.pendingOpen = nil
			return m, m.openVideo(entry)
		case "esc":
			m.pendingOpen = nil
		}
		return m, nil
	}
	if m.opening {
		return m, nil
	}
	if m.showDetails {
		if keystroke == "i" || keystroke == "esc" {
			m.showDetails = false
		}
		return m, nil
	}
	if keystroke == "esc" && m.searchQuery != "" {
		m.clearSearch()
		return m, nil
	}

	switch keystroke {
	case "up", "k":
		if !m.loading && m.err == nil && m.selected > 0 {
			m.selected--
			m.clearNotice()
			m.updateListOffset()
		}
	case "down", "j":
		if !m.loading && m.err == nil && m.selected < len(m.visibleEntries)-1 {
			m.selected++
			m.clearNotice()
			m.updateListOffset()
		}
	case "enter", "l":
		if !m.loading && m.err == nil && len(m.visibleEntries) > 0 {
			return m, m.activateSelected()
		}
	case "left", "h", "backspace":
		return m.goBack()
	case "i":
		if !m.loading && m.err == nil && len(m.visibleEntries) > 0 {
			m.showDetails = true
		}
	case "w":
		if !m.loading && m.err == nil && len(m.visibleEntries) > 0 && !m.savingWatched {
			return m, m.toggleSelectedWatched()
		}
	case "f":
		if !m.loading && m.err == nil && len(m.entries) > 0 {
			m.watchedFilter = m.watchedFilter.next()
			m.refreshVisibleEntries()
			m.selected = 0
			m.listOffset = 0
			m.notice = "Filter: " + m.watchedFilter.label() + "."
			m.noticeIsError = false
		}
	case "/":
		if !m.loading && m.err == nil && len(m.entries) > 0 {
			m.searching = true
			m.clearNotice()
		}
	case "r":
		if m.err != nil {
			return m, m.startLoad(m.currentDirectory, m.targetSelection)
		}
	}
	return m, nil
}

func (m *Model) activateSelected() tea.Cmd {
	entry := m.selectedEntry()
	if entry == nil {
		return nil
	}
	if !entry.IsCollection {
		if isVideoFile(entry.Name) {
			m.pendingOpen = cloneEntry(entry)
			m.clearNotice()
		} else {
			m.notice = "Unsupported file type. Only MKV and MP4 videos can be opened."
			m.noticeIsError = true
		}
		return nil
	}
	if entry.URL == nil {
		return nil
	}
	selectedEntryIndex := m.visibleEntries[m.selected]
	m.history = append(m.history, navigationFrame{
		directory: cloneURL(m.currentDirectory),
		selected:  selectedEntryIndex,
	})
	m.currentDirectory = cloneURL(entry.URL)
	return m.startLoad(m.currentDirectory, 0)
}

func (m *Model) openVideo(entry *webdav.Entry) tea.Cmd {
	m.opening = true
	m.clearNotice()
	mediaURL := cloneURL(entry.URL)
	return func() tea.Msg {
		if mediaURL == nil {
			return videoOpenFailedMsg{err: errors.New("video URL is unavailable")}
		}
		if m.player == nil {
			return videoOpenFailedMsg{err: player.ErrUnavailable}
		}
		if err := m.player.Open(m.ctx, mediaURL); err != nil {
			return videoOpenFailedMsg{err: err}
		}
		return videoOpenedMsg{}
	}
}

func (m *Model) toggleSelectedWatched() tea.Cmd {
	entry := m.selectedEntry()
	if entry == nil || !tracksWatchedState(*entry) {
		m.notice = "Only directories and video files can be tracked."
		m.noticeIsError = true
		return nil
	}
	identifier, ok := watchedEntryID(m.watchedScope, *entry)
	if !ok {
		m.notice = "Could not identify this entry for watched history."
		m.noticeIsError = true
		return nil
	}
	if m.watchedHistory == nil {
		m.notice = "Watched history is unavailable."
		m.noticeIsError = true
		return nil
	}
	_, currentlyWatched := m.watchedIDs[identifier]
	nextWatched := !currentlyWatched
	m.savingWatched = true
	m.clearNotice()
	history := m.watchedHistory
	return func() tea.Msg {
		return watchedSavedMsg{
			identifier: identifier,
			directory:  entry.IsCollection,
			watched:    nextWatched,
			err:        history.Set(identifier, nextWatched),
		}
	}
}

func (m *Model) refreshEntryWatched() {
	m.entryWatched = make([]bool, len(m.entries))
	for index, entry := range m.entries {
		identifier, ok := watchedEntryID(m.watchedScope, entry)
		if !ok {
			continue
		}
		_, m.entryWatched[index] = m.watchedIDs[identifier]
	}
}

func (m *Model) handleSearchKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.Keystroke() {
	case "esc":
		m.clearSearch()
	case "enter":
		m.searching = false
	case "up":
		if m.selected > 0 {
			m.selected--
			m.updateListOffset()
		}
	case "down":
		if m.selected < len(m.visibleEntries)-1 {
			m.selected++
			m.updateListOffset()
		}
	case "backspace":
		m.searchQuery = removeLastRune(m.searchQuery)
		m.refreshVisibleEntries()
		m.selected = 0
		m.listOffset = 0
	default:
		text := printableSearchText(msg.Key().Text)
		if text != "" {
			m.searchQuery += text
			m.refreshVisibleEntries()
			m.selected = 0
			m.listOffset = 0
		}
	}
	return m, nil
}

func (m *Model) clearSearch() {
	m.searching = false
	m.searchQuery = ""
	m.refreshVisibleEntries()
	m.selected = clampSelection(m.selected, len(m.visibleEntries))
	m.updateListOffset()
}

func (m *Model) refreshVisibleEntries() {
	m.visibleEntries = m.visibleEntries[:0]
	query := strings.ToLower(m.searchQuery)
	for index, entry := range m.entries {
		if query != "" && !strings.Contains(strings.ToLower(entry.Name), query) {
			continue
		}
		watched := index < len(m.entryWatched) && m.entryWatched[index]
		if m.watchedFilter.matches(entry, watched) {
			m.visibleEntries = append(m.visibleEntries, index)
		}
	}
}

func printableSearchText(value string) string {
	return strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return -1
		}
		return character
	}, value)
}

func removeLastRune(value string) string {
	characters := []rune(value)
	if len(characters) == 0 {
		return ""
	}
	return string(characters[:len(characters)-1])
}

func (m *Model) clearNotice() {
	m.notice = ""
	m.noticeIsError = false
}

func (m *Model) goBack() (tea.Model, tea.Cmd) {
	if len(m.history) == 0 {
		return m, nil
	}
	last := len(m.history) - 1
	frame := m.history[last]
	m.history = m.history[:last]
	m.currentDirectory = cloneURL(frame.directory)
	return m, m.startLoad(m.currentDirectory, frame.selected)
}

func sortedEntries(entries []webdav.Entry) []webdav.Entry {
	result := append([]webdav.Entry(nil), entries...)
	sort.SliceStable(result, func(left, right int) bool {
		if result[left].IsCollection != result[right].IsCollection {
			return result[left].IsCollection
		}
		return strings.ToLower(result[left].Name) < strings.ToLower(result[right].Name)
	})
	return result
}

func visibleRange(selected, total, limit, offset int) (int, int) {
	if total <= 0 || limit <= 0 {
		return 0, 0
	}
	if total <= limit {
		return 0, total
	}
	maximumStart := total - limit
	start := min(max(0, offset), maximumStart)
	margin := min(listScrolloff, max(0, (limit-1)/2))
	if selected < start+margin {
		start = selected - margin
	} else if selected > start+limit-1-margin {
		start = selected - limit + 1 + margin
	}
	start = min(max(0, start), maximumStart)
	return start, start + limit
}

func (m *Model) updateListOffset() {
	if m == nil {
		return
	}
	m.listOffset, _ = visibleRange(
		m.selected,
		len(m.visibleEntries),
		m.browserBodyHeight(),
		m.listOffset,
	)
}

func clampSelection(selected, total int) int {
	if total == 0 || selected < 0 {
		return 0
	}
	if selected >= total {
		return total - 1
	}
	return selected
}

func cloneURL(value *url.URL) *url.URL {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneEntry(value *webdav.Entry) *webdav.Entry {
	if value == nil {
		return nil
	}
	copy := *value
	copy.URL = cloneURL(value.URL)
	return &copy
}

func isVideoFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".mkv", ".mp4":
		return true
	default:
		return false
	}
}

func displayText(value string) string {
	return strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return '�'
		}
		return character
	}, value)
}

func formatSize(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB"}
	value := float64(size)
	unit := "B"
	for _, candidate := range units {
		value /= 1024
		unit = candidate
		if value < 1024 {
			break
		}
	}
	return fmt.Sprintf("%.1f %s", value, unit)
}

func friendlyError(err error) string {
	var netErr net.Error
	switch {
	case errors.Is(err, webdav.ErrInvalidURL):
		return "the WebDAV URL is invalid"
	case errors.Is(err, webdav.ErrAuthentication):
		return "the server rejected the credentials"
	case errors.Is(err, webdav.ErrUnexpectedStatus):
		return "the server did not return a valid WebDAV response"
	case errors.Is(err, webdav.ErrInvalidResponse):
		return "the WebDAV XML response is invalid"
	case errors.Is(err, context.DeadlineExceeded):
		return "the server took too long to respond"
	case errors.Is(err, context.Canceled):
		return "operation canceled"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "the server took too long to respond"
	case errors.As(err, &netErr):
		return "the server is unreachable"
	default:
		return displayText(err.Error())
	}
}

func playerError(err error) string {
	switch {
	case errors.Is(err, player.ErrUnsupportedPlatform):
		return "The selected video player is not supported on this platform."
	case errors.Is(err, player.ErrUnavailable):
		return "No compatible video player is available."
	}
	return "Could not open video: " + displayText(err.Error())
}
