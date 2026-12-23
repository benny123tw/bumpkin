// Package config loads .bumpkin.yaml.
package config

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// FileNames are the config file names, in order of preference.
var FileNames = []string{".bumpkin.yaml", ".bumpkin.yml"}

// Config is the bumpkin configuration.
type Config struct {
	Prefix string `yaml:"prefix"`
	Remote string `yaml:"remote"`
	Hooks  Hooks  `yaml:"hooks"`
}

// Hooks are the shell commands to run in each phase.
type Hooks struct {
	PreTag   []string `yaml:"pre-tag"`
	PostTag  []string `yaml:"post-tag"`
	PostPush []string `yaml:"post-push"`
}

// Default returns the configuration used when there is no config file.
func Default() *Config { return &Config{Prefix: "v", Remote: "origin"} }

// Load loads the first of FileNames that exists in dir, or the defaults if none does.
func Load(dir string) (*Config, error) {
	for _, name := range FileNames {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			return LoadFile(path)
		}
	}
	return Default(), nil
}

// LoadFile loads a config file. A missing file or an empty value yields the default.
func LoadFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}
	cfg.Prefix = cmp.Or(cfg.Prefix, "v")
	cfg.Remote = cmp.Or(cfg.Remote, "origin")
	return &cfg, nil
}
