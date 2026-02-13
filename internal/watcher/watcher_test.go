package watcher

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWatch(t *testing.T) {
	dir := t.TempDir()

	// init a git repo so .git filter works
	gitDir := filepath.Join(dir, ".git")
	require.NoError(t, os.MkdirAll(gitDir, 0755))

	done := make(chan struct{})
	defer close(done)

	ch, err := Watch(dir, done)
	require.NoError(t, err)
	require.NotNil(t, ch)

	// wait for watcher to settle
	time.Sleep(100 * time.Millisecond)

	// create a file to trigger an event
	require.NoError(t, os.WriteFile(filepath.Join(dir, "test.txt"), []byte("hello"), 0644))

	select {
	case ev := <-ch:
		assert.NotEmpty(t, ev.Paths)
		assert.Contains(t, ev.Paths, "test.txt")
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for watcher event")
	}
}

func TestWatchIgnoresGitDir(t *testing.T) {
	dir := t.TempDir()

	gitDir := filepath.Join(dir, ".git")
	require.NoError(t, os.MkdirAll(gitDir, 0755))

	done := make(chan struct{})
	defer close(done)

	ch, err := Watch(dir, done)
	require.NoError(t, err)

	time.Sleep(100 * time.Millisecond)

	// write to .git — should be ignored
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "index"), []byte("data"), 0644))

	// write a real file to make sure the watcher works
	time.Sleep(100 * time.Millisecond)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "real.txt"), []byte("data"), 0644))

	select {
	case ev := <-ch:
		for _, p := range ev.Paths {
			assert.NotContains(t, p, ".git")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for watcher event")
	}
}

func TestWatchDebounce(t *testing.T) {
	dir := t.TempDir()

	gitDir := filepath.Join(dir, ".git")
	require.NoError(t, os.MkdirAll(gitDir, 0755))

	done := make(chan struct{})
	defer close(done)

	ch, err := Watch(dir, done)
	require.NoError(t, err)

	time.Sleep(100 * time.Millisecond)

	// rapid-fire writes — should be debounced into one event
	for i := 0; i < 5; i++ {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "file.txt"), []byte("v"+string(rune('0'+i))), 0644))
		time.Sleep(50 * time.Millisecond)
	}

	select {
	case ev := <-ch:
		assert.NotEmpty(t, ev.Paths)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for debounced event")
	}
}

func TestWatchNewSubdir(t *testing.T) {
	dir := t.TempDir()

	gitDir := filepath.Join(dir, ".git")
	require.NoError(t, os.MkdirAll(gitDir, 0755))

	done := make(chan struct{})
	defer close(done)

	ch, err := Watch(dir, done)
	require.NoError(t, err)

	time.Sleep(100 * time.Millisecond)

	// create a new subdirectory and file in it
	subdir := filepath.Join(dir, "newdir")
	require.NoError(t, os.MkdirAll(subdir, 0755))
	time.Sleep(100 * time.Millisecond)
	require.NoError(t, os.WriteFile(filepath.Join(subdir, "file.txt"), []byte("hi"), 0644))

	select {
	case ev := <-ch:
		assert.NotEmpty(t, ev.Paths)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for event from new subdir")
	}
}

func TestWatchDoneStops(t *testing.T) {
	dir := t.TempDir()

	gitDir := filepath.Join(dir, ".git")
	require.NoError(t, os.MkdirAll(gitDir, 0755))

	done := make(chan struct{})

	ch, err := Watch(dir, done)
	require.NoError(t, err)

	// close done to stop watching
	close(done)

	// wait for channel to close
	time.Sleep(200 * time.Millisecond)

	_, ok := <-ch
	assert.False(t, ok, "channel should be closed after done signal")
}
