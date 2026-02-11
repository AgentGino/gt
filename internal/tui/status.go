package tui

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/himakarreddy/gt/internal/ai"
	gitpkg "github.com/himakarreddy/gt/internal/git"
	"github.com/himakarreddy/gt/internal/watcher"
)

// ── styles ──────────────────────────────────────────────────────────────

var (
	accentColor = lipgloss.Color("205")
	greenColor  = lipgloss.Color("120")
	yellowColor = lipgloss.Color("214")
	redColor    = lipgloss.Color("196")
	dimColor    = lipgloss.Color("240")
	whiteColor  = lipgloss.Color("255")
	cyanColor   = lipgloss.Color("81")
	magColor    = lipgloss.Color("141")
	orangeColor = lipgloss.Color("208")

	logoStyle   = lipgloss.NewStyle().Bold(true).Foreground(accentColor)
	branchStyle = lipgloss.NewStyle().Bold(true).Foreground(cyanColor)
	remoteStyle = lipgloss.NewStyle().Foreground(dimColor)
	aheadStyle  = lipgloss.NewStyle().Foreground(greenColor).Bold(true)
	behindStyle = lipgloss.NewStyle().Foreground(redColor).Bold(true)
	modelStyle  = lipgloss.NewStyle().Foreground(magColor)
	sepStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("236"))

	thStyle = lipgloss.NewStyle().Foreground(dimColor).Bold(true).Underline(true)

	cursorActive   = lipgloss.NewStyle().Foreground(accentColor).Bold(true)
	checkOn        = lipgloss.NewStyle().Foreground(greenColor).Bold(true)
	checkOff       = lipgloss.NewStyle().Foreground(dimColor)
	statusModified = lipgloss.NewStyle().Foreground(yellowColor).Bold(true)
	statusAdded    = lipgloss.NewStyle().Foreground(greenColor).Bold(true)
	statusDeleted  = lipgloss.NewStyle().Foreground(redColor).Bold(true)
	statusUntrack  = lipgloss.NewStyle().Foreground(dimColor)
	dirStyle       = lipgloss.NewStyle().Foreground(dimColor)
	fnameStyle     = lipgloss.NewStyle().Foreground(whiteColor).Bold(true)
	msgReady       = lipgloss.NewStyle().Foreground(greenColor)
	msgLoading     = lipgloss.NewStyle().Foreground(yellowColor)
	msgErr         = lipgloss.NewStyle().Foreground(redColor)

	helpDim    = lipgloss.NewStyle().Foreground(dimColor)
	helpKey    = lipgloss.NewStyle().Foreground(whiteColor).Bold(true)
	countStyle = lipgloss.NewStyle().Foreground(greenColor).Bold(true)

	successBanner = lipgloss.NewStyle().Foreground(greenColor).Bold(true)
	errBanner     = lipgloss.NewStyle().Foreground(redColor).Bold(true)

	warnBg  = lipgloss.NewStyle().Foreground(orangeColor).Bold(true)
	warnDim = lipgloss.NewStyle().Foreground(yellowColor)
	warnKey = lipgloss.NewStyle().Foreground(whiteColor).Bold(true).Background(orangeColor)
)

// ── model ───────────────────────────────────────────────────────────────

// maxConcurrent limits parallel API requests to avoid rate limits and timeouts.
const maxConcurrent = 3

type fileEntry struct {
	change    gitpkg.FileChange
	commitMsg string
	loading   bool
	err       error
	selected  bool
	diffHash  string // sha256 of last diff used for AI generation
}

type StatusModel struct {
	files       []fileEntry
	cursor      int
	aiClient    *ai.Client
	branch      gitpkg.BranchInfo
	modelName   string
	width       int
	height      int
	committed   bool
	commitCount int
	commitErr   error
	quitting    bool

	// concurrency tracking
	inflight int
	queue    []int // indices waiting to be sent

	// gitignore
	noGitignore      bool
	generatingIgnore bool
	ignoreGenerated  bool
	ignoreErr        error

	// watch mode
	watching   bool
	watchCh    <-chan watcher.Event
	watchDone  chan struct{}
	lastChange string // last changed file indicator
}

// ── messages ────────────────────────────────────────────────────────────

type commitMsgResult struct {
	index    int
	msg      string
	diffHash string
	err      error
}

type commitDoneMsg struct {
	err   error
	count int
}

type gitignoreGenerated struct {
	err error
}

type filesRefreshed struct {
	changes []gitpkg.FileChange
}

type fileChangedMsg struct {
	paths []string
}

// ── commands ────────────────────────────────────────────────────────────

func generateMsg(client *ai.Client, index int, path string) tea.Cmd {
	return func() tea.Msg {
		diff, err := gitpkg.Diff(path)
		if err != nil {
			return commitMsgResult{index: index, err: err}
		}
		if diff == "" {
			diff = "(new file or binary)"
		}

		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(diff)))

		if len(diff) > 4000 {
			diff = diff[:4000] + "\n... (truncated)"
		}

		msg, err := client.GenerateCommitMessage(context.Background(), path, diff)
		if err != nil {
			return commitMsgResult{index: index, err: err}
		}
		msg = strings.TrimSpace(msg)
		msg = strings.Trim(msg, "`\"")
		return commitMsgResult{index: index, msg: msg, diffHash: hash}
	}
}

func generateGitignore(client *ai.Client) tea.Cmd {
	return func() tea.Msg {
		files := gitpkg.ListProjectFiles()
		content, err := client.GenerateGitignore(context.Background(), files)
		if err != nil {
			return gitignoreGenerated{err: err}
		}

		root := gitpkg.RepoRoot()
		if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(content), 0644); err != nil {
			return gitignoreGenerated{err: err}
		}
		return gitignoreGenerated{}
	}
}

func refreshFiles() tea.Cmd {
	return func() tea.Msg {
		changes, _ := gitpkg.Status()
		return filesRefreshed{changes: changes}
	}
}

// waitForWatch blocks until the watcher sends an event, then returns it as a msg.
func waitForWatch(ch <-chan watcher.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return nil
		}
		return fileChangedMsg{paths: ev.Paths}
	}
}

// ── constructor ─────────────────────────────────────────────────────────

func NewStatusModel(changes []gitpkg.FileChange, client *ai.Client, modelName string, watch bool) StatusModel {
	files := make([]fileEntry, 0, len(changes))
	queue := make([]int, 0, len(changes))
	for i, c := range changes {
		files = append(files, fileEntry{
			change:   c,
			loading:  true,
			selected: false,
		})
		queue = append(queue, i)
	}

	m := StatusModel{
		files:       files,
		aiClient:    client,
		branch:      gitpkg.Branch(),
		modelName:   modelName,
		width:       100,
		height:      30,
		noGitignore: !gitpkg.HasGitignore(),
		queue:       queue,
		watching:    watch,
	}

	if watch {
		done := make(chan struct{})
		root := gitpkg.RepoRoot()
		ch, err := watcher.Watch(root, done)
		if err == nil {
			m.watchCh = ch
			m.watchDone = done
		}
	}

	return m
}

// drainQueue sends up to maxConcurrent requests from the pending queue.
func (m *StatusModel) drainQueue() tea.Cmd {
	var cmds []tea.Cmd
	for m.inflight < maxConcurrent && len(m.queue) > 0 {
		idx := m.queue[0]
		m.queue = m.queue[1:]
		m.inflight++
		cmds = append(cmds, generateMsg(m.aiClient, idx, m.files[idx].change.Path))
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

func (m StatusModel) Init() tea.Cmd {
	cmds := []tea.Cmd{m.drainQueue()}
	if m.watching && m.watchCh != nil {
		cmds = append(cmds, waitForWatch(m.watchCh))
	}
	return tea.Batch(cmds...)
}

// ── update ──────────────────────────────────────────────────────────────

func (m StatusModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case commitMsgResult:
		if msg.index < len(m.files) {
			m.files[msg.index].loading = false
			if msg.err != nil {
				m.files[msg.index].err = msg.err
			} else {
				m.files[msg.index].commitMsg = msg.msg
				m.files[msg.index].diffHash = msg.diffHash
			}
		}
		m.inflight--
		return m, m.drainQueue()

	case commitDoneMsg:
		m.committed = true
		m.commitErr = msg.err
		m.commitCount = msg.count
		if m.watching && m.watchCh != nil {
			// after commit, refresh file list and keep watching
			return m, tea.Batch(refreshFiles(), waitForWatch(m.watchCh))
		}
		return m, nil

	case fileChangedMsg:
		m.lastChange = strings.Join(msg.paths, ", ")
		// re-run git status, carry the changed paths so we know what to regen
		cmds := []tea.Cmd{refreshFiles()}
		// keep listening for next event
		if m.watchCh != nil {
			cmds = append(cmds, waitForWatch(m.watchCh))
		}
		return m, tea.Batch(cmds...)

	case gitignoreGenerated:
		m.generatingIgnore = false
		if msg.err != nil {
			m.ignoreErr = msg.err
		} else {
			m.ignoreGenerated = true
			m.noGitignore = false
			// refresh file list — gitignore now hides some files
			return m, refreshFiles()
		}
		return m, nil

	case filesRefreshed:
		// build old state lookup by path
		oldByPath := make(map[string]fileEntry, len(m.files))
		for _, f := range m.files {
			oldByPath[f.change.Path] = f
		}

		newFiles := make([]fileEntry, 0, len(msg.changes))
		var newQueue []int
		for _, c := range msg.changes {
			old, existed := oldByPath[c.Path]

			if existed && !old.loading && old.err == nil && old.diffHash != "" {
				// file existed before with a resolved message —
				// check if the diff actually changed by hashing current diff
				currentDiff, _ := gitpkg.Diff(c.Path)
				if currentDiff == "" {
					currentDiff = "(new file or binary)"
				}
				currentHash := fmt.Sprintf("%x", sha256.Sum256([]byte(currentDiff)))

				if currentHash == old.diffHash {
					// diff unchanged — keep everything as-is
					old.change = c // update status in case it changed (e.g. M -> MM)
					newFiles = append(newFiles, old)
					continue
				}
				// diff changed — regen but preserve selection
				entry := fileEntry{
					change:   c,
					loading:  true,
					selected: old.selected,
				}
				idx := len(newFiles)
				newFiles = append(newFiles, entry)
				newQueue = append(newQueue, idx)
			} else if existed && old.loading {
				// still loading from a previous request — keep it
				newFiles = append(newFiles, old)
			} else {
				// brand new file — queue for generation
				entry := fileEntry{
					change:  c,
					loading: true,
				}
				idx := len(newFiles)
				newFiles = append(newFiles, entry)
				newQueue = append(newQueue, idx)
			}
		}

		m.files = newFiles
		m.queue = newQueue
		m.inflight = 0
		if m.cursor >= len(m.files) {
			m.cursor = max(0, len(m.files)-1)
		}

		return m, m.drainQueue()

	case tea.KeyMsg:
		if m.committed {
			if m.watching {
				// reset committed state and continue watching
				m.committed = false
				m.commitErr = nil
				m.commitCount = 0
				return m, refreshFiles()
			}
			return m, tea.Quit
		}

		switch msg.String() {
		case "ctrl+c", "q":
			m.quitting = true
			if m.watchDone != nil {
				close(m.watchDone)
			}
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.files)-1 {
				m.cursor++
			}
		case " ":
			if m.cursor < len(m.files) {
				m.files[m.cursor].selected = !m.files[m.cursor].selected
			}
		case "a":
			allSelected := true
			for _, f := range m.files {
				if !f.selected {
					allSelected = false
					break
				}
			}
			for i := range m.files {
				m.files[i].selected = !allSelected
			}
		case "enter", "c":
			return m, m.doCommit()
		case "r":
			if m.cursor < len(m.files) && !m.files[m.cursor].loading {
				m.files[m.cursor].loading = true
				m.files[m.cursor].err = nil
				m.inflight++
				return m, generateMsg(m.aiClient, m.cursor, m.files[m.cursor].change.Path)
			}
		case "g":
			if m.noGitignore && !m.generatingIgnore {
				m.generatingIgnore = true
				m.ignoreErr = nil
				return m, generateGitignore(m.aiClient)
			}
		}
	}

	return m, nil
}

func (m *StatusModel) doCommit() tea.Cmd {
	return func() tea.Msg {
		var selected []fileEntry
		for _, f := range m.files {
			if f.selected && !f.loading && f.err == nil {
				selected = append(selected, f)
			}
		}
		if len(selected) == 0 {
			return commitDoneMsg{err: fmt.Errorf("no files selected — use space to select files first")}
		}

		for _, f := range selected {
			if err := gitpkg.CommitFiles([]string{f.change.Path}, f.commitMsg); err != nil {
				return commitDoneMsg{err: fmt.Errorf("%s: %w", f.change.Path, err)}
			}
		}

		return commitDoneMsg{count: len(selected)}
	}
}

// ── view ────────────────────────────────────────────────────────────────

func (m StatusModel) View() string {
	if m.quitting {
		return ""
	}

	w := m.width
	if w < 60 {
		w = 60
	}
	if w > 120 {
		w = 120
	}

	var b strings.Builder

	b.WriteString(m.renderHeader(w))
	b.WriteString("\n")

	// gitignore warning
	if m.noGitignore {
		b.WriteString(m.renderGitignoreWarning())
	}
	if m.ignoreGenerated {
		b.WriteString("  " + successBanner.Render(".gitignore created") + " " + helpDim.Render("— file list refreshed") + "\n\n")
	}
	if m.ignoreErr != nil {
		b.WriteString("  " + errBanner.Render("gitignore error: ") + m.ignoreErr.Error() + "\n\n")
	}

	// committed result
	if m.committed {
		b.WriteString("\n")
		if m.commitErr != nil {
			b.WriteString("  " + errBanner.Render("ERROR ") + " " + m.commitErr.Error() + "\n")
		} else {
			b.WriteString("  " + successBanner.Render(fmt.Sprintf("COMMITTED %d files", m.commitCount)) + " " + helpDim.Render("as individual commits") + "\n")
		}
		if m.watching {
			b.WriteString("\n  " + helpDim.Render("watching for changes...  press any key to continue"))
		} else {
			b.WriteString("\n  " + helpDim.Render("press any key to exit"))
		}
		return b.String()
	}

	// table header
	b.WriteString(m.renderTableHeader(w))

	// file rows with scrolling
	extraLines := 12
	if m.noGitignore {
		extraLines += 3
	}
	visible := m.height - extraLines
	if visible < 5 {
		visible = 5
	}
	if visible > len(m.files) {
		visible = len(m.files)
	}

	start := 0
	if m.cursor >= visible {
		start = m.cursor - visible + 1
	}
	end := start + visible
	if end > len(m.files) {
		end = len(m.files)
		start = max(0, end-visible)
	}

	if start > 0 {
		b.WriteString("  " + helpDim.Render(fmt.Sprintf("  ... %d more above", start)) + "\n")
	}

	for i := start; i < end; i++ {
		b.WriteString(m.renderRow(i, w))
	}

	if end < len(m.files) {
		b.WriteString("  " + helpDim.Render(fmt.Sprintf("  ... %d more below", len(m.files)-end)) + "\n")
	}

	b.WriteString("\n")
	b.WriteString(m.renderFooter(w))

	return b.String()
}

func (m StatusModel) renderGitignoreWarning() string {
	var b strings.Builder

	if m.generatingIgnore {
		b.WriteString("  " + warnBg.Render("WARNING") + " " + warnDim.Render("no .gitignore found — generating with AI...") + "\n\n")
	} else {
		b.WriteString("  " + warnBg.Render("WARNING") + " " + warnDim.Render("no .gitignore found") + "  ")
		b.WriteString(helpDim.Render("press ") + warnKey.Render(" g ") + helpDim.Render(" to generate one with AI"))
		b.WriteString("\n\n")
	}

	return b.String()
}

func (m StatusModel) renderHeader(w int) string {
	var b strings.Builder

	sep := sepStyle.Render(strings.Repeat("─", w))

	b.WriteString("\n")
	title := logoStyle.Render("gt")
	branch := branchStyle.Render(" " + m.branch.Name)

	var syncInfo string
	if m.branch.HasRemote {
		syncInfo = remoteStyle.Render(" → " + m.branch.Remote)
		if m.branch.Ahead > 0 {
			syncInfo += " " + aheadStyle.Render(fmt.Sprintf("↑%d", m.branch.Ahead))
		}
		if m.branch.Behind > 0 {
			syncInfo += " " + behindStyle.Render(fmt.Sprintf("↓%d", m.branch.Behind))
		}
		if m.branch.Ahead == 0 && m.branch.Behind == 0 {
			syncInfo += " " + helpDim.Render("in sync")
		}
	} else {
		syncInfo = remoteStyle.Render(" (no remote)")
	}

	model := modelStyle.Render("model: " + m.modelName)

	var watchBadge string
	if m.watching {
		watchBadge = "  " + helpDim.Render("│") + "  " + successBanner.Render("watching")
	}

	b.WriteString("  " + title + branch + syncInfo + "  " + helpDim.Render("│") + "  " + model + watchBadge + "\n")
	b.WriteString("  " + sep + "\n")

	return b.String()
}

func (m StatusModel) renderTableHeader(_ int) string {
	hdr := fmt.Sprintf("  %-4s %-10s %-30s %s",
		thStyle.Render("SEL"),
		thStyle.Render("STATUS"),
		thStyle.Render("FILE"),
		thStyle.Render("COMMIT MESSAGE"),
	)
	return hdr + "\n"
}

func (m StatusModel) renderRow(i, _ int) string {
	f := m.files[i]

	cur := "  "
	if m.cursor == i {
		cur = cursorActive.Render("▸ ")
	}

	check := checkOff.Render("○ ")
	if f.selected {
		check = checkOn.Render("● ")
	}

	label := gitpkg.StatusLabel(f.change.Status)
	var stBadge string
	switch {
	case f.change.Status == "M":
		stBadge = statusModified.Render(fmt.Sprintf("%-10s", label))
	case f.change.Status == "A":
		stBadge = statusAdded.Render(fmt.Sprintf("%-10s", label))
	case f.change.Status == "D":
		stBadge = statusDeleted.Render(fmt.Sprintf("%-10s", label))
	default:
		stBadge = statusUntrack.Render(fmt.Sprintf("%-10s", label))
	}

	dir := filepath.Dir(f.change.Path)
	base := filepath.Base(f.change.Path)
	var filePart string
	if dir == "." {
		filePart = fnameStyle.Render(fmt.Sprintf("%-30s", base))
	} else {
		display := dirStyle.Render(dir+"/") + fnameStyle.Render(base)
		visLen := len(dir) + 1 + len(base)
		pad := 30 - visLen
		if pad < 1 {
			pad = 1
		}
		filePart = display + strings.Repeat(" ", pad)
	}

	var msg string
	switch {
	case f.loading:
		msg = msgLoading.Render("⟳ generating...")
	case f.err != nil:
		msg = msgErr.Render("✗ error")
	default:
		msg = msgReady.Render(f.commitMsg)
	}

	return cur + check + stBadge + " " + filePart + msg + "\n"
}

func (m StatusModel) renderFooter(w int) string {
	sel := 0
	loading := 0
	for _, f := range m.files {
		if f.selected {
			sel++
		}
		if f.loading {
			loading++
		}
	}

	var b strings.Builder

	sep := sepStyle.Render(strings.Repeat("─", w))
	b.WriteString("  " + sep + "\n")

	stats := fmt.Sprintf("  %s selected of %d files",
		countStyle.Render(fmt.Sprintf("%d", sel)),
		len(m.files),
	)
	if loading > 0 {
		stats += "  " + msgLoading.Render(fmt.Sprintf("(%d generating...)", loading))
	}
	b.WriteString(stats + "\n")

	if m.watching && m.lastChange != "" {
		// truncate if too long
		lc := m.lastChange
		if len(lc) > 60 {
			lc = lc[:57] + "..."
		}
		b.WriteString("  " + helpDim.Render("last change: "+lc) + "\n")
	}
	b.WriteString("\n")

	keys := []struct{ key, desc string }{
		{"space", "select"},
		{"a", "all"},
		{"j/k", "move"},
		{"r", "regen"},
		{"c", "commit"},
	}
	if m.noGitignore {
		keys = append(keys, struct{ key, desc string }{"g", "gitignore"})
	}
	keys = append(keys, struct{ key, desc string }{"q", "quit"})

	var parts []string
	for _, k := range keys {
		parts = append(parts, helpKey.Render(k.key)+" "+helpDim.Render(k.desc))
	}
	b.WriteString("  " + strings.Join(parts, helpDim.Render(" │ ")))

	return b.String()
}
