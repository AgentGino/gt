package tui

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	gitpkg "github.com/agentgino/gt/internal/git"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func configureStatusTestGitUser(t *testing.T) {
	t.Helper()
	require.NoError(t, exec.Command("git", "config", "user.email", "test@example.com").Run())
	require.NoError(t, exec.Command("git", "config", "user.name", "Test User").Run())
}

func TestDoCommitRejectsWhenNoFilesSelected(t *testing.T) {
	m := StatusModel{
		files: []fileEntry{
			{change: gitpkg.FileChange{Path: "a.txt"}, commitMsg: "fix(test): update a"},
		},
	}

	msg := m.doCommit()().(commitDoneMsg)

	require.Error(t, msg.err)
	assert.Contains(t, msg.err.Error(), "no files selected")
	assert.Equal(t, 0, msg.count)
}

func TestDoCommitCommitsOnlySelectedReadyFiles(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	require.NoError(t, os.Chdir(dir))
	defer os.Chdir(oldDir)

	require.NoError(t, gitpkg.InitRepo())
	configureStatusTestGitUser(t)
	require.NoError(t, os.WriteFile("selected.txt", []byte("base\n"), 0644))
	require.NoError(t, os.WriteFile("already-staged.txt", []byte("base\n"), 0644))
	require.NoError(t, gitpkg.Add("selected.txt", "already-staged.txt"))
	require.NoError(t, gitpkg.Commit("initial"))

	require.NoError(t, os.WriteFile("selected.txt", []byte("selected change\n"), 0644))
	require.NoError(t, os.WriteFile("already-staged.txt", []byte("staged change\n"), 0644))
	require.NoError(t, gitpkg.Add("already-staged.txt"))

	m := StatusModel{
		files: []fileEntry{
			{change: gitpkg.FileChange{Path: "selected.txt"}, commitMsg: "fix(test): update selected", selected: true},
			{change: gitpkg.FileChange{Path: "already-staged.txt"}, commitMsg: "fix(test): update staged", selected: false},
		},
	}

	msg := m.doCommit()().(commitDoneMsg)

	require.NoError(t, msg.err)
	assert.Equal(t, 1, msg.count)

	showOut, err := exec.Command("git", "show", "--name-only", "--format=", "HEAD").Output()
	require.NoError(t, err)
	assert.Equal(t, []string{"selected.txt"}, strings.Fields(string(showOut)))

	statusOut, err := exec.Command("git", "status", "--porcelain", "--", "already-staged.txt").Output()
	require.NoError(t, err)
	assert.Equal(t, "M  already-staged.txt", strings.TrimSpace(string(statusOut)))
}
