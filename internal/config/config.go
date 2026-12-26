// Package config loads and saves DiffHub's persistent configuration.
//
// Configuration is stored as JSON in <user config dir>/diffhub/config.json
// and contains only registered repository paths and their selection state.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Repository is one registered Git repository with its selection state.
type Repository struct {
	Path     string `json:"path"`
	Selected bool   `json:"selected"`
}

// Config is the complete persisted application configuration.
type Config struct {
	Repositories []Repository `json:"repositories"`
}

// ErrInvalid is returned when the configuration file exists but cannot be parsed.
// The caller must not silently overwrite the invalid file.
var ErrInvalid = errors.New("invalid configuration file")

// Path returns the full path of the configuration file.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine config directory: %w", err)
	}
	return filepath.Join(dir, "diffhub", "config.json"), nil
}

// Load reads the configuration file.
//
// A missing file or missing parent directory returns an empty configuration
// without error (first launch). A file that exists but contains invalid JSON
// returns ErrInvalid wrapped with context.
func Load() (Config, error) {
	path, err := Path()
	if err != nil {
		return Config{}, err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{Repositories: []Repository{}}, nil
		}
		return Config{}, fmt.Errorf("cannot read %s: %w", path, err)
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("%w: %s: %v", ErrInvalid, path, err)
	}
	if cfg.Repositories == nil {
		cfg.Repositories = []Repository{}
	}
	return cfg, nil
}

// Save writes the configuration atomically.
//
// The data is first written to a temporary file in the same directory and
// then renamed over the target, reducing the risk of a corrupt file when
// the process is interrupted mid-write.
func Save(cfg Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cannot create config directory %s: %w", dir, err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("cannot encode configuration: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("cannot create temporary config file: %w", err)
	}
	tmpName := tmp.Name()

	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr != nil || closeErr != nil {
		os.Remove(tmpName)
		if writeErr != nil {
			return fmt.Errorf("cannot write configuration: %w", writeErr)
		}
		return fmt.Errorf("cannot close temporary config file: %w", closeErr)
	}

	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("cannot replace %s: %w", path, err)
	}
	return nil
}

// IndexOf returns the position of the repository with the given path,
// or -1 when it is not registered. Paths are compared exactly because
// they are normalized to repository roots before registration.
func (c *Config) IndexOf(path string) int {
	for i, r := range c.Repositories {
		if r.Path == path {
			return i
		}
	}
	return -1
}

// Add appends a new repository. It reports false when a repository with
// the same normalized path is already registered.
func (c *Config) Add(path string, selected bool) bool {
	if c.IndexOf(path) >= 0 {
		return false
	}
	c.Repositories = append(c.Repositories, Repository{Path: path, Selected: selected})
	return true
}

// Remove deletes the repository at index i.
func (c *Config) Remove(i int) {
	c.Repositories = append(c.Repositories[:i], c.Repositories[i+1:]...)
}

// Toggle flips the selection state of the repository at index i.
func (c *Config) Toggle(i int) {
	c.Repositories[i].Selected = !c.Repositories[i].Selected
}

// Selected returns all currently selected repositories in stored order.
func (c *Config) Selected() []Repository {
	var out []Repository
	for _, r := range c.Repositories {
		if r.Selected {
			out = append(out, r)
		}
	}
	return out
}
