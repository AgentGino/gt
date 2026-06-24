package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func configureTestGitUser(t *testing.T) {
	t.Helper()
	require.NoError(t, exec.Command("git", "config", "user.email", "test@example.com").Run())
	require.NoError(t, exec.Command("git", "config", "user.name", "Test User").Run())
}

func TestIsRepo(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	require.NoError(t, os.Chdir(dir))
	defer os.Chdir(oldDir)

	require.NoError(t, InitRepo())
	assert.True(t, IsRepo())
}

func TestIsRepoNot(t *testing.T) {
	dir := t.TempDir()
	assert.False(t, IsRepoInDir(dir))
}

func TestStatusEmpty(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	require.NoError(t, os.Chdir(dir))
	defer os.Chdir(oldDir)

	require.NoError(t, InitRepo())

	changes, err := Status()
	require.NoError(t, err)
	assert.Empty(t, changes)
}

func TestStatusUntracked(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	require.NoError(t, os.Chdir(dir))
	defer os.Chdir(oldDir)

	require.NoError(t, InitRepo())

	require.NoError(t, os.WriteFile("test.txt", []byte("hello"), 0644))

	changes, err := Status()
	require.NoError(t, err)
	require.Len(t, changes, 1)
	assert.Equal(t, "test.txt", changes[0].Path)
	assert.Equal(t, "??", changes[0].Status)
}

func TestStatusModified(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	require.NoError(t, os.Chdir(dir))
	defer os.Chdir(oldDir)

	require.NoError(t, InitRepo())
	configureTestGitUser(t)
	require.NoError(t, os.WriteFile("test.txt", []byte("hello"), 0644))
	require.NoError(t, Add("test.txt"))
	require.NoError(t, Commit("initial"))

	require.NoError(t, os.WriteFile("test.txt", []byte("hello world"), 0644))

	changes, err := Status()
	require.NoError(t, err)
	require.Len(t, changes, 1)
	assert.Equal(t, "test.txt", changes[0].Path)
	assert.Equal(t, "M", changes[0].Status)
}

func TestStatusLabel(t *testing.T) {
	assert.Equal(t, "modified", StatusLabel("M"))
	assert.Equal(t, "added", StatusLabel("A"))
	assert.Equal(t, "deleted", StatusLabel("D"))
	assert.Equal(t, "untracked", StatusLabel("??"))
	assert.Equal(t, "renamed", StatusLabel("R"))
	assert.Equal(t, "copied", StatusLabel("C"))
	assert.Equal(t, "XY", StatusLabel("XY"))
}

func TestBranch(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	require.NoError(t, os.Chdir(dir))
	defer os.Chdir(oldDir)

	require.NoError(t, InitRepo())
	configureTestGitUser(t)
	require.NoError(t, os.WriteFile("test.txt", []byte("hello"), 0644))
	require.NoError(t, Add("test.txt"))
	require.NoError(t, Commit("initial"))

	info := Branch()
	assert.NotEmpty(t, info.Name)
	assert.False(t, info.HasRemote)
	assert.Equal(t, 0, info.Ahead)
	assert.Equal(t, 0, info.Behind)
}

func TestCurrentBranchName(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	require.NoError(t, os.Chdir(dir))
	defer os.Chdir(oldDir)

	require.NoError(t, InitRepo())
	configureTestGitUser(t)
	require.NoError(t, os.WriteFile("test.txt", []byte("hello"), 0644))
	require.NoError(t, Add("test.txt"))
	require.NoError(t, Commit("initial"))

	name := CurrentBranchName()
	assert.NotEmpty(t, name)
}

func TestCommitFilesOnlyCommitsRequestedPath(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	require.NoError(t, os.Chdir(dir))
	defer os.Chdir(oldDir)

	require.NoError(t, InitRepo())
	configureTestGitUser(t)
	require.NoError(t, os.WriteFile("selected.txt", []byte("base\n"), 0644))
	require.NoError(t, os.WriteFile("already-staged.txt", []byte("base\n"), 0644))
	require.NoError(t, Add("selected.txt", "already-staged.txt"))
	require.NoError(t, Commit("initial"))

	require.NoError(t, os.WriteFile("selected.txt", []byte("selected change\n"), 0644))
	require.NoError(t, os.WriteFile("already-staged.txt", []byte("staged change\n"), 0644))
	require.NoError(t, Add("already-staged.txt"))

	require.NoError(t, CommitFiles([]string{"selected.txt"}, "update selected only"))

	showOut, err := exec.Command("git", "show", "--name-only", "--format=", "HEAD").Output()
	require.NoError(t, err)
	committedFiles := strings.Fields(string(showOut))
	assert.Equal(t, []string{"selected.txt"}, committedFiles)

	statusOut, err := exec.Command("git", "status", "--porcelain", "--", "already-staged.txt").Output()
	require.NoError(t, err)
	assert.Equal(t, "M  already-staged.txt", strings.TrimSpace(string(statusOut)))
}

func TestHasGitignore(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	require.NoError(t, os.Chdir(dir))
	defer os.Chdir(oldDir)

	require.NoError(t, InitRepo())

	assert.False(t, HasGitignore())

	require.NoError(t, os.WriteFile(".gitignore", []byte("node_modules\n"), 0644))

	assert.True(t, HasGitignore())
}

func TestListProjectFiles(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	require.NoError(t, os.Chdir(dir))
	defer os.Chdir(oldDir)

	require.NoError(t, InitRepo())
	require.NoError(t, os.MkdirAll("src", 0755))
	require.NoError(t, os.WriteFile("main.go", []byte("package main"), 0644))
	require.NoError(t, os.WriteFile("src/lib.go", []byte("package lib"), 0644))

	files := ListProjectFiles()
	assert.Contains(t, files, "main.go")
	assert.Contains(t, files, filepath.Join("src", "lib.go"))
}

func TestUnquoteGitPath(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{`"file with spaces.txt"`, "file with spaces.txt"},
		{`"file"`, "file"},
		{`normal.txt`, "normal.txt"},
		{`"file\twith\ttabs.txt"`, "file\twith\ttabs.txt"},
	}

	for _, tt := range tests {
		result := unquoteGitPath(tt.input)
		assert.Equal(t, tt.expected, result)
	}
}
