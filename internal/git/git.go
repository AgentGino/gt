package git

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type FileChange struct {
	Path   string
	Status string // "M", "A", "D", "??", "R", "C"
}

func IsRepo() bool {
	cmd := exec.Command("git", "rev-parse", "--is-inside-work-tree")
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

func IsRepoInDir(dir string) bool {
	cmd := exec.Command("git", "rev-parse", "--is-inside-work-tree")
	cmd.Dir = dir
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

// repoRoot returns the top-level directory of the git repo.
func repoRoot() (string, error) {
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("getting repo root: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Status returns all changed files, expanding untracked directories into
// individual file entries so subdirectories are handled properly.
// Uses -uall to force git to list every untracked file, not just the parent dir.
func Status() ([]FileChange, error) {
	cmd := exec.Command("git", "status", "--porcelain", "-uall")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("running git status: %w", err)
	}

	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return nil, nil
	}

	lines := strings.Split(raw, "\n")
	changes := make([]FileChange, 0, len(lines))
	for _, line := range lines {
		if len(line) < 4 {
			continue
		}

		// porcelain v1 format: XY<space>PATH
		// XY = columns 0,1 (index status, worktree status)
		// column 2 = always a space separator
		// column 3+ = file path
		//
		// however, to be safe against edge cases, find the path by
		// looking for the first non-space character after the 2-char status.
		status := line[:2]
		rest := line[2:]
		pathPart := strings.TrimLeft(rest, " ")

		statusClean := strings.TrimSpace(status)
		if statusClean == "" || pathPart == "" {
			continue
		}

		// handle renamed/copied: "R  old -> new" or "C  old -> new"
		if strings.HasPrefix(statusClean, "R") || strings.HasPrefix(statusClean, "C") {
			parts := strings.SplitN(pathPart, " -> ", 2)
			if len(parts) == 2 {
				pathPart = parts[1]
			}
		}

		// git quotes paths with special chars / spaces
		pathPart = unquoteGitPath(pathPart)
		pathPart = strings.TrimSpace(pathPart)

		if pathPart == "" {
			continue
		}

		changes = append(changes, FileChange{
			Path:   pathPart,
			Status: statusClean,
		})
	}

	return changes, nil
}

// unquoteGitPath removes surrounding quotes and unescapes backslash sequences
// that git uses for paths with spaces or non-ASCII chars.
func unquoteGitPath(p string) string {
	if len(p) < 2 || p[0] != '"' || p[len(p)-1] != '"' {
		return p
	}
	p = p[1 : len(p)-1]
	p = strings.ReplaceAll(p, "\\\\", "\x00") // temp placeholder
	p = strings.ReplaceAll(p, "\\\"", "\"")
	p = strings.ReplaceAll(p, "\\n", "\n")
	p = strings.ReplaceAll(p, "\\t", "\t")
	p = strings.ReplaceAll(p, "\x00", "\\")
	return p
}

// Diff returns the diff for a given file path.
// Handles tracked (modified/staged) and untracked files, including those in subdirs.
func Diff(path string) (string, error) {
	root := RepoRoot()

	// 1. try unstaged diff for tracked files
	cmd := exec.Command("git", "diff", "--", path)
	cmd.Dir = root
	out, err := cmd.Output()
	if err == nil && len(out) > 0 {
		return string(out), nil
	}

	// 2. try staged (cached) diff
	cmd = exec.Command("git", "diff", "--cached", "--", path)
	cmd.Dir = root
	out, err = cmd.Output()
	if err == nil && len(out) > 0 {
		return string(out), nil
	}

	// 3. untracked file — use --no-index against /dev/null
	cmd = exec.Command("git", "diff", "--no-index", "--", "/dev/null", path)
	cmd.Dir = root
	out, err = cmd.Output()
	if err != nil {
		// exit code 1 is normal for --no-index when files differ
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return string(out), nil
		}
	}
	if len(out) > 0 {
		return string(out), nil
	}

	// 4. fallback: read file contents directly (binary or weird state)
	return readFileContent(path)
}

// readFileContent reads the file and wraps it as a pseudo-diff so the AI
// still gets useful context for untracked/new files where git diff fails.
func readFileContent(path string) (string, error) {
	// resolve relative to repo root
	root, err := repoRoot()
	if err != nil {
		root = "."
	}
	fullPath := filepath.Join(root, path)

	info, err := os.Stat(fullPath)
	if err != nil {
		return "", fmt.Errorf("stat %s: %w", path, err)
	}
	if info.IsDir() {
		return fmt.Sprintf("(directory: %s)", path), nil
	}
	// skip large or binary files
	if info.Size() > 100_000 {
		return fmt.Sprintf("(large file: %s, %d bytes)", path, info.Size()), nil
	}

	data, err := os.ReadFile(fullPath)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}

	// detect binary
	for _, b := range data[:min(len(data), 512)] {
		if b == 0 {
			return fmt.Sprintf("(binary file: %s, %d bytes)", path, len(data)), nil
		}
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("--- /dev/null\n+++ b/%s\n", path))
	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		b.WriteString("+" + line + "\n")
	}
	return b.String(), nil
}

type BranchInfo struct {
	Name      string
	Remote    string
	Ahead     int
	Behind    int
	HasRemote bool
}

func Branch() BranchInfo {
	info := BranchInfo{}

	// current branch name
	cmd := exec.Command("git", "branch", "--show-current")
	if out, err := cmd.Output(); err == nil {
		info.Name = strings.TrimSpace(string(out))
	}
	if info.Name == "" {
		// detached HEAD
		cmd = exec.Command("git", "rev-parse", "--short", "HEAD")
		if out, err := cmd.Output(); err == nil {
			info.Name = "HEAD@" + strings.TrimSpace(string(out))
		} else {
			info.Name = "(no commits)"
		}
	}

	// upstream remote
	cmd = exec.Command("git", "rev-parse", "--abbrev-ref", info.Name+"@{upstream}")
	if out, err := cmd.Output(); err == nil {
		info.Remote = strings.TrimSpace(string(out))
		info.HasRemote = true
	}

	if !info.HasRemote {
		return info
	}

	// ahead/behind
	cmd = exec.Command("git", "rev-list", "--left-right", "--count", info.Name+"..."+info.Remote)
	if out, err := cmd.Output(); err == nil {
		parts := strings.Fields(strings.TrimSpace(string(out)))
		if len(parts) == 2 {
			info.Ahead, _ = strconv.Atoi(parts[0])
			info.Behind, _ = strconv.Atoi(parts[1])
		}
	}

	return info
}

func Add(paths ...string) error {
	root := RepoRoot()
	args := append([]string{"add", "--"}, paths...)
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git add: %s: %w", string(out), err)
	}
	return nil
}

func Commit(message string) error {
	root := RepoRoot()
	cmd := exec.Command("git", "commit", "-m", message)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git commit: %s: %w", string(out), err)
	}
	return nil
}

func CommitFiles(files []string, message string) error {
	if err := Add(files...); err != nil {
		return err
	}

	root := RepoRoot()
	args := []string{"commit", "--only", "-m", message, "--"}
	args = append(args, files...)
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git commit: %s: %w", string(out), err)
	}
	return nil
}

func StatusLabel(status string) string {
	switch status {
	case "M":
		return "modified"
	case "A":
		return "added"
	case "D":
		return "deleted"
	case "??":
		return "untracked"
	case "R":
		return "renamed"
	case "C":
		return "copied"
	default:
		return status
	}
}

// InitRepo runs git init in the current directory if not already a repo.
func InitRepo() error {
	if IsRepo() {
		return nil
	}
	cmd := exec.Command("git", "init")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git init: %s: %w", string(out), err)
	}
	return nil
}

func InitRepoInDir(dir string) error {
	cmd := exec.Command("git", "init")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git init: %s: %w", string(out), err)
	}
	return nil
}

// HasRemote checks if a remote with the given name exists.
func HasRemote(name string) bool {
	cmd := exec.Command("git", "remote", "get-url", name)
	return cmd.Run() == nil
}

func HasRemoteInDir(dir, name string) bool {
	cmd := exec.Command("git", "remote", "get-url", name)
	cmd.Dir = dir
	return cmd.Run() == nil
}

func AddRemote(name, url string) error {
	cmd := exec.Command("git", "remote", "add", name, url)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git remote add: %s: %w", string(out), err)
	}
	return nil
}

func AddRemoteInDir(dir, name, url string) error {
	cmd := exec.Command("git", "remote", "add", name, url)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git remote add: %s: %w", string(out), err)
	}
	return nil
}

func SetRemoteURL(name, url string) error {
	cmd := exec.Command("git", "remote", "set-url", name, url)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git remote set-url: %s: %w", string(out), err)
	}
	return nil
}

func SetRemoteURLInDir(dir, name, url string) error {
	cmd := exec.Command("git", "remote", "set-url", name, url)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git remote set-url: %s: %w", string(out), err)
	}
	return nil
}

// HasGhCLI checks if the GitHub CLI is installed and authenticated.
func HasGhCLI() bool {
	cmd := exec.Command("gh", "auth", "status")
	return cmd.Run() == nil
}

// CreateGhRepo creates a GitHub repo using the gh CLI.
// Returns the repo URL (HTTPS or SSH based on useSSH flag).
func CreateGhRepo(name string, private bool, useSSH bool) (string, error) {
	args := []string{"repo", "create", name}
	if private {
		args = append(args, "--private")
	} else {
		args = append(args, "--public")
	}

	cmd := exec.Command("gh", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("gh repo create: %s: %w", strings.TrimSpace(string(out)), err)
	}

	raw := strings.TrimSpace(string(out))

	var httpsURL string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "https://github.com/") {
			httpsURL = line
			break
		}
	}

	if httpsURL != "" {
		path := strings.TrimPrefix(httpsURL, "https://github.com/")
		path = strings.TrimSuffix(path, ".git")
		if useSSH {
			return fmt.Sprintf("git@github.com:%s.git", path), nil
		}
		return fmt.Sprintf("https://github.com/%s.git", path), nil
	}

	if !strings.Contains(name, "/") {
		user, _ := GhUser()
		if user != "" {
			if useSSH {
				return fmt.Sprintf("git@github.com:%s/%s.git", user, name), nil
			}
			return fmt.Sprintf("https://github.com/%s/%s.git", user, name), nil
		}
	}
	if useSSH {
		return fmt.Sprintf("git@github.com:%s.git", name), nil
	}
	return fmt.Sprintf("https://github.com/%s.git", name), nil
}

// GhUser returns the authenticated GitHub username.
func GhUser() (string, error) {
	cmd := exec.Command("gh", "api", "user", "--jq", ".login")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("getting gh user: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// HasGitignore checks if a .gitignore file exists at the repo root.
func HasGitignore() bool {
	root, err := repoRoot()
	if err != nil {
		root = "."
	}
	_, err = os.Stat(filepath.Join(root, ".gitignore"))
	return err == nil
}

// RepoRoot returns the top-level directory (exported for external use).
func RepoRoot() string {
	root, err := repoRoot()
	if err != nil {
		return "."
	}
	return root
}

// ListProjectFiles returns a sample of filenames in the repo to help AI
// understand the project type (for gitignore generation).
func ListProjectFiles() []string {
	root, err := repoRoot()
	if err != nil {
		root = "."
	}

	var files []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		// skip .git
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(root, path)
			files = append(files, rel)
		}
		// cap at 200 files for prompt size
		if len(files) >= 200 {
			return filepath.SkipAll
		}
		return nil
	})
	return files
}

// ── gh CLI checks ───────────────────────────────────────────────────────

// IsGhInstalled checks if the gh CLI binary is on PATH.
func IsGhInstalled() bool {
	_, err := exec.LookPath("gh")
	return err == nil
}

// IsGhAuthenticated checks if gh is logged in.
func IsGhAuthenticated() bool {
	cmd := exec.Command("gh", "auth", "status")
	return cmd.Run() == nil
}

// GhStatus returns a human-readable gh CLI status.
// Returns ("ok", nil) if installed and authenticated.
// Returns (reason, nil) if not installed or not authenticated.
func GhStatus() (string, error) {
	if !IsGhInstalled() {
		return "not_installed", nil
	}
	if !IsGhAuthenticated() {
		return "not_authenticated", nil
	}
	return "ok", nil
}

// ── push ────────────────────────────────────────────────────────────────

// Push pushes the current branch to origin. If setUpstream is true, it sets
// the upstream tracking reference (for first push of a new branch).
func Push(setUpstream bool) error {
	root := RepoRoot()
	branch := Branch()

	args := []string{"push"}
	if setUpstream {
		args = append(args, "-u", "origin", branch.Name)
	}

	cmd := exec.Command("git", args...)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git push: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// CreateBranchAndPush creates a new branch from the current HEAD, switches
// to it, and pushes it to origin with upstream tracking.
func CreateBranchAndPush(branchName string) error {
	root := RepoRoot()

	// create and switch to new branch
	cmd := exec.Command("git", "checkout", "-b", branchName)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git checkout -b: %s: %w", strings.TrimSpace(string(out)), err)
	}

	// push with upstream
	cmd = exec.Command("git", "push", "-u", "origin", branchName)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git push: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// CurrentBranchName returns just the current branch name.
func CurrentBranchName() string {
	cmd := exec.Command("git", "branch", "--show-current")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
