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

	// Dir is where the hooks run. Empty means the working directory.
	Dir string `yaml:"-"`
}

// Hooks are the shell commands to run in each phase.
type Hooks struct {
	PreTag   []string `yaml:"pre-tag"`
	PostTag  []string `yaml:"post-tag"`
	PostPush []string `yaml:"post-push"`
}

// Default returns the configuration used when there is no config file.
func Default() *Config { return &Config{Prefix: "v", Remote: "origin"} }

// Load loads the config file nearest to dir, which is in dir or in a parent up to the root
// of the git worktree. Without one it returns the defaults.
func Load(dir string) (*Config, error) {
	for {
		for _, name := range FileNames {
			path := filepath.Join(dir, name)
			if !exists(path) {
				continue
			}
			cfg, err := LoadFile(path)
			if err != nil {
				return nil, err
			}
			cfg.Dir = dir
			return cfg, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir || exists(filepath.Join(dir, ".git")) {
			return Default(), nil
		}
		dir = parent
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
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
