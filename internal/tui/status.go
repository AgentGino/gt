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

// DefaultMaxConcurrent is used if no config value is provided.
const DefaultMaxConcurrent = 5

// push mode states
const (
	pushNone      = iota // default — not in push flow
	pushChoose           // choosing: current branch vs new branch
	pushInputName        // typing new branch name
	pushRunning          // push in progress
)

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
	maxConcurrent int
	inflight      int
	queue         []int // indices waiting to be sent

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

	// push mode
	pushState     int
	pushChoice    int    // 0 = current branch, 1 = new branch
	pushBranchBuf string // text input for new branch name
	pushErr       error
	pushSuccess   string // success message after push
	ghStatus      string // "ok", "not_installed", "not_authenticated"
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
	err     error
}

type fileChangedMsg struct {
	paths []string
}

type pushDoneMsg struct {
	err        error
	branchName string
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
		changes, err := gitpkg.Status()
		return filesRefreshed{changes: changes, err: err}
	}
}

func pushCurrentBranch() tea.Cmd {
	return func() tea.Msg {
		branch := gitpkg.CurrentBranchName()
		needsUpstream := !gitpkg.Branch().HasRemote
		if err := gitpkg.Push(needsUpstream); err != nil {
			return pushDoneMsg{err: err, branchName: branch}
		}
		return pushDoneMsg{branchName: branch}
	}
}

func pushNewBranch(name string) tea.Cmd {
	return func() tea.Msg {
		if err := gitpkg.CreateBranchAndPush(name); err != nil {
			return pushDoneMsg{err: err, branchName: name}
		}
		return pushDoneMsg{branchName: name}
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

func NewStatusModel(changes []gitpkg.FileChange, client *ai.Client, modelName string, watch bool, maxConcurrent ...int) StatusModel {
	concurrency := DefaultMaxConcurrent
	if len(maxConcurrent) > 0 && maxConcurrent[0] > 0 {
		concurrency = maxConcurrent[0]
	}

	files := make([]fileEntry, 0, len(changes))
	for _, c := range changes {
		files = append(files, fileEntry{
			change:   c,
			loading:  true,
			selected: false,
		})
	}

	inflight := min(concurrency, len(files))
	queue := make([]int, 0, len(files))
	for i := inflight; i < len(files); i++ {
		queue = append(queue, i)
	}

	m := StatusModel{
		files:         files,
		aiClient:      client,
		branch:        gitpkg.Branch(),
		modelName:     modelName,
		width:         100,
		height:        30,
		noGitignore:   !gitpkg.HasGitignore(),
		queue:         queue,
		inflight:      inflight,
		maxConcurrent: concurrency,
		watching:      watch,
	}

	// check gh CLI status
	ghSt, _ := gitpkg.GhStatus()
	m.ghStatus = ghSt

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
	for m.inflight < m.maxConcurrent && len(m.queue) > 0 {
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
	// drainQueue is a pointer receiver and Init is a value receiver.
	// BubbleTea discards the model returned by Init(), so mutations to
	// inflight/queue via drainQueue would be lost. Instead, we pre-drained
	// in the constructor — inflight and queue are already set correctly.
	// Just fire the commands for the pre-drained items.
	var cmds []tea.Cmd
	for i := range m.files {
		if i >= m.inflight {
			break
		}
		cmds = append(cmds, generateMsg(m.aiClient, i, m.files[i].change.Path))
	}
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
		if msg.err != nil {
			m.committed = true
			m.commitErr = msg.err
			m.commitCount = msg.count
			return m, nil
		}
		// success — refresh file list and stay in TUI
		m.commitCount = msg.count
		m.committed = true
		return m, refreshFiles()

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
		// clear committed banner
		m.committed = false
		m.commitErr = nil

		if msg.err != nil {
			// show error but don't wipe existing file list
			m.commitErr = fmt.Errorf("refresh failed: %w", msg.err)
			m.committed = true
			return m, nil
		}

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

	case pushDoneMsg:
		m.pushState = pushNone
		if msg.err != nil {
			m.pushErr = msg.err
		} else {
			m.pushSuccess = fmt.Sprintf("pushed to %s", msg.branchName)
			// refresh branch info after push
			m.branch = gitpkg.Branch()
		}
		return m, nil

	case tea.KeyMsg:
		// dismiss push result banners on any key
		if m.pushErr != nil {
			m.pushErr = nil
			return m, nil
		}
		if m.pushSuccess != "" {
			m.pushSuccess = ""
			return m, nil
		}

		if m.committed && m.commitErr != nil {
			// dismiss error, refresh
			m.committed = false
			m.commitErr = nil
			return m, refreshFiles()
		}

		// push mode: choosing current vs new branch
		if m.pushState == pushChoose {
			switch msg.String() {
			case "up", "k":
				if m.pushChoice > 0 {
					m.pushChoice--
				}
			case "down", "j":
				if m.pushChoice < 1 {
					m.pushChoice++
				}
			case "enter":
				if m.pushChoice == 0 {
					// push to current branch
					m.pushState = pushRunning
					return m, pushCurrentBranch()
				}
				// new branch — switch to text input
				m.pushState = pushInputName
				m.pushBranchBuf = ""
				return m, nil
			case "esc", "q":
				m.pushState = pushNone
				return m, nil
			}
			return m, nil
		}

		// push mode: typing new branch name
		if m.pushState == pushInputName {
			switch msg.String() {
			case "enter":
				name := strings.TrimSpace(m.pushBranchBuf)
				if name == "" {
					return m, nil
				}
				m.pushState = pushRunning
				return m, pushNewBranch(name)
			case "esc":
				m.pushState = pushChoose
				return m, nil
			case "backspace":
				if len(m.pushBranchBuf) > 0 {
					m.pushBranchBuf = m.pushBranchBuf[:len(m.pushBranchBuf)-1]
				}
			case "ctrl+c":
				m.quitting = true
				if m.watchDone != nil {
					close(m.watchDone)
				}
				return m, tea.Quit
			default:
				// only accept printable characters for branch name
				r := msg.String()
				if len(r) == 1 && r[0] >= 32 && r[0] < 127 {
					m.pushBranchBuf += r
				}
			}
			return m, nil
		}

		// push running — ignore keys
		if m.pushState == pushRunning {
			return m, nil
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
		case "p":
			if m.ghStatus != "ok" {
				// can't push without gh — do nothing, banner is visible
				return m, nil
			}
			if !gitpkg.HasRemote("origin") {
				m.pushErr = fmt.Errorf("no remote 'origin' configured — run 'gt init -r <name>' first")
				return m, nil
			}
			m.pushState = pushChoose
			m.pushChoice = 0
			m.pushErr = nil
			m.pushSuccess = ""
			return m, nil
		}
	}

	return m, nil
}

func (m StatusModel) doCommit() tea.Cmd {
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

	// gh CLI warning
	if m.ghStatus == "not_installed" {
		b.WriteString("  " + warnBg.Render("GH CLI") + " " + warnDim.Render("not installed — push disabled") + "  ")
		b.WriteString(helpDim.Render("install: ") + fnameStyle.Render("https://cli.github.com") + "\n\n")
	} else if m.ghStatus == "not_authenticated" {
		b.WriteString("  " + warnBg.Render("GH CLI") + " " + warnDim.Render("not authenticated — push disabled") + "  ")
		b.WriteString(helpDim.Render("run: ") + fnameStyle.Render("gh auth login") + "\n\n")
	}

	// push result banners
	if m.pushErr != nil {
		b.WriteString("  " + errBanner.Render("PUSH ERROR") + " " + m.pushErr.Error() + "\n")
		b.WriteString("  " + helpDim.Render("press any key to dismiss") + "\n\n")
	}
	if m.pushSuccess != "" {
		b.WriteString("  " + successBanner.Render("PUSHED") + " " + helpDim.Render(m.pushSuccess) + "\n")
		b.WriteString("  " + helpDim.Render("press any key to dismiss") + "\n\n")
	}

	// committed result — only shows for errors now, success refreshes inline
	if m.committed {
		b.WriteString("\n")
		if m.commitErr != nil {
			b.WriteString("  " + errBanner.Render("ERROR ") + " " + m.commitErr.Error() + "\n")
			b.WriteString("\n  " + helpDim.Render("press any key to continue"))
		}
		return b.String()
	}

	// push mode overlay
	if m.pushState == pushChoose {
		b.WriteString(m.renderPushChooser())
		return b.String()
	}
	if m.pushState == pushInputName {
		b.WriteString(m.renderBranchInput())
		return b.String()
	}
	if m.pushState == pushRunning {
		b.WriteString("\n  " + msgLoading.Render("pushing...") + "\n")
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

func (m StatusModel) renderPushChooser() string {
	var b strings.Builder
	branchName := gitpkg.CurrentBranchName()
	if branchName == "" {
		branchName = m.branch.Name
	}

	b.WriteString("\n  " + logoStyle.Render("Push to remote") + "\n\n")

	options := []string{
		fmt.Sprintf("Push to current branch (%s)", branchName),
		"Push to a new branch",
	}

	for i, opt := range options {
		cursor := "  "
		style := helpDim
		if i == m.pushChoice {
			cursor = cursorActive.Render("▸ ")
			style = fnameStyle
		}
		b.WriteString("  " + cursor + style.Render(opt) + "\n")
	}

	b.WriteString("\n  " + helpDim.Render("enter") + " " + helpKey.Render("select") +
		helpDim.Render("  │  ") +
		helpDim.Render("esc") + " " + helpKey.Render("cancel") + "\n")

	return b.String()
}

func (m StatusModel) renderBranchInput() string {
	var b strings.Builder

	b.WriteString("\n  " + logoStyle.Render("New branch name") + "\n\n")

	display := m.pushBranchBuf + "█"
	b.WriteString("  " + fnameStyle.Render("> ") + display + "\n")

	b.WriteString("\n  " + helpDim.Render("enter") + " " + helpKey.Render("confirm") +
		helpDim.Render("  │  ") +
		helpDim.Render("esc") + " " + helpKey.Render("back") + "\n")

	return b.String()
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
	if m.ghStatus == "ok" {
		keys = append(keys, struct{ key, desc string }{"p", "push"})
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
