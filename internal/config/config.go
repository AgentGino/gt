package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type Config struct {
	APIKey         string `yaml:"api_key"`
	Model          string `yaml:"model"`
	RemoteProtocol string `yaml:"remote_protocol"`
	MaxConcurrent  int    `yaml:"max_concurrent"`
	DebounceMs     int    `yaml:"debounce_ms"`
}

func Default() *Config {
	return &Config{
		RemoteProtocol: "https",
		MaxConcurrent:  5,
		DebounceMs:     500,
	}
}

func Path() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".gt.yaml"
	}
	return filepath.Join(home, ".gt.yaml")
}

func Load() (*Config, error) {
	cfg := Default()

	data, err := os.ReadFile(Path())
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, fmt.Errorf("reading config: %w", err)
	}

	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}

	if cfg.MaxConcurrent == 0 {
		cfg.MaxConcurrent = 5
	}
	if cfg.DebounceMs == 0 {
		cfg.DebounceMs = 500
	}
	if cfg.RemoteProtocol == "" {
		cfg.RemoteProtocol = "https"
	}

	return cfg, nil
}

func Save(cfg *Config) error {
	if cfg.MaxConcurrent == 0 {
		cfg.MaxConcurrent = 5
	}
	if cfg.DebounceMs == 0 {
		cfg.DebounceMs = 500
	}
	if cfg.RemoteProtocol == "" {
		cfg.RemoteProtocol = "https"
	}

	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshaling config: %w", err)
	}
	if err := os.WriteFile(Path(), data, 0600); err != nil {
		return fmt.Errorf("writing config: %w", err)
	}
	return nil
}
