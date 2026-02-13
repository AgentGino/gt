package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefault(t *testing.T) {
	cfg := Default()

	assert.Equal(t, "https", cfg.RemoteProtocol)
	assert.Equal(t, 5, cfg.MaxConcurrent)
	assert.Equal(t, 500, cfg.DebounceMs)
	assert.Empty(t, cfg.APIKey)
	assert.Empty(t, cfg.Model)
}

func TestPath(t *testing.T) {
	home, err := os.UserHomeDir()
	require.NoError(t, err)

	expected := filepath.Join(home, ".gt.yaml")
	assert.Equal(t, expected, Path())
}

func TestLoadNotExist(t *testing.T) {
	tmpDir := t.TempDir()

	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tmpDir)
	defer os.Setenv("HOME", originalHome)

	cfg, err := Load()
	require.NoError(t, err)

	assert.Equal(t, "https", cfg.RemoteProtocol)
	assert.Equal(t, 5, cfg.MaxConcurrent)
	assert.Equal(t, 500, cfg.DebounceMs)
}

func TestSaveAndLoad(t *testing.T) {
	tmpDir := t.TempDir()

	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tmpDir)
	defer os.Setenv("HOME", originalHome)

	cfg := &Config{
		APIKey:         "test-key-123",
		Model:          "test/model",
		RemoteProtocol: "ssh",
		MaxConcurrent:  10,
		DebounceMs:     1000,
	}

	require.NoError(t, Save(cfg))

	loaded, err := Load()
	require.NoError(t, err)

	assert.Equal(t, cfg.APIKey, loaded.APIKey)
	assert.Equal(t, cfg.Model, loaded.Model)
	assert.Equal(t, cfg.RemoteProtocol, loaded.RemoteProtocol)
	assert.Equal(t, cfg.MaxConcurrent, loaded.MaxConcurrent)
	assert.Equal(t, cfg.DebounceMs, loaded.DebounceMs)
}

func TestLoadInvalidYAML(t *testing.T) {
	tmpDir := t.TempDir()

	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tmpDir)
	defer os.Setenv("HOME", originalHome)

	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, ".gt.yaml"), []byte("invalid: yaml: content: ["), 0600))

	_, err := Load()
	assert.Error(t, err)
}

func TestSaveDefaults(t *testing.T) {
	tmpDir := t.TempDir()

	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tmpDir)
	defer os.Setenv("HOME", originalHome)

	cfg := &Config{
		APIKey: "test-key",
		Model:  "test/model",
	}

	require.NoError(t, Save(cfg))

	loaded, err := Load()
	require.NoError(t, err)

	assert.Equal(t, "https", loaded.RemoteProtocol)
	assert.Equal(t, 5, loaded.MaxConcurrent)
	assert.Equal(t, 500, loaded.DebounceMs)
}

func TestSaveFilePermissions(t *testing.T) {
	tmpDir := t.TempDir()

	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tmpDir)
	defer os.Setenv("HOME", originalHome)

	cfg := &Config{APIKey: "secret", Model: "m"}
	require.NoError(t, Save(cfg))

	info, err := os.Stat(filepath.Join(tmpDir, ".gt.yaml"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
}
