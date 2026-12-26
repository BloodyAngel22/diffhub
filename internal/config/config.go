// Package config loads and saves DiffHub's persistent configuration.
//
// Configuration is stored as JSON in <user config dir>/diffhub/config.json
// and contains registered repository paths, selection state, and optional
// single-level groups.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Group — логическая группа репозиториев с постоянным идентификатором.
type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Repository is one registered Git repository with its selection state.
type Repository struct {
	Path     string `json:"path"`
	Selected bool   `json:"selected"`
	GroupID  string `json:"group_id,omitempty"`
}

// Config is the complete persisted application configuration.
type Config struct {
	Groups       []Group      `json:"groups,omitempty"`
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
			return Config{Groups: []Group{}, Repositories: []Repository{}}, nil
		}
		return Config{}, fmt.Errorf("cannot read %s: %w", path, err)
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("%w: %s: %v", ErrInvalid, path, err)
	}
	if cfg.Groups == nil {
		cfg.Groups = []Group{}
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

// Add appends a new repository to Ungrouped. It reports false when a
// repository with the same normalized path is already registered.
func (c *Config) Add(path string, selected bool) bool {
	return c.AddWithGroup(path, selected, "")
}

// AddWithGroup добавляет репозиторий с необязательным идентификатором
// группы. Возвращает false, если путь уже зарегистрирован.
func (c *Config) AddWithGroup(path string, selected bool, groupID string) bool {
	if c.IndexOf(path) >= 0 {
		return false
	}
	c.Repositories = append(c.Repositories, Repository{
		Path:     path,
		Selected: selected,
		GroupID:  groupID,
	})
	return true
}

// MoveRepository меняет группу зарегистрированного репозитория.
// Пустой groupID переносит репозиторий в Ungrouped.
func (c *Config) MoveRepository(path, groupID string) bool {
	idx := c.IndexOf(path)
	if idx < 0 {
		return false
	}
	c.Repositories[idx].GroupID = groupID
	return true
}

// GroupIndexByID возвращает индекс группы по её постоянному ID или -1.
func (c *Config) GroupIndexByID(id string) int {
	for i, g := range c.Groups {
		if g.ID == id {
			return i
		}
	}
	return -1
}

// GroupByID находит группу по её постоянному ID.
func (c *Config) GroupByID(id string) (Group, bool) {
	idx := c.GroupIndexByID(id)
	if idx < 0 {
		return Group{}, false
	}
	return c.Groups[idx], true
}

// GroupByName находит группу по отображаемому имени без учёта регистра
// и крайних пробелов.
func (c *Config) GroupByName(name string) (Group, bool) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return Group{}, false
	}
	for _, g := range c.Groups {
		if strings.EqualFold(strings.TrimSpace(g.Name), trimmed) {
			return g, true
		}
	}
	return Group{}, false
}

// CreateGroup создаёт новую группу с уникальным постоянным ID.
// Пустые и дублирующиеся имена (без учёта регистра) отклоняются.
func (c *Config) CreateGroup(name string) (Group, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return Group{}, errors.New("group name cannot be empty")
	}
	if _, exists := c.GroupByName(trimmed); exists {
		return Group{}, fmt.Errorf("group %q already exists", trimmed)
	}
	id, err := c.newGroupID()
	if err != nil {
		return Group{}, err
	}
	g := Group{ID: id, Name: trimmed}
	c.Groups = append(c.Groups, g)
	return g, nil
}

// RenameGroup переименовывает существующую группу с сохранением её ID.
func (c *Config) RenameGroup(id, name string) error {
	idx := c.GroupIndexByID(id)
	if idx < 0 {
		return errors.New("group not found")
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return errors.New("group name cannot be empty")
	}
	for i, g := range c.Groups {
		if i != idx && strings.EqualFold(strings.TrimSpace(g.Name), trimmed) {
			return fmt.Errorf("group %q already exists", trimmed)
		}
	}
	c.Groups[idx].Name = trimmed
	return nil
}

// DeleteGroup удаляет группу и переносит все её репозитории в Ungrouped.
func (c *Config) DeleteGroup(id string) bool {
	idx := c.GroupIndexByID(id)
	if idx < 0 {
		return false
	}
	c.Groups = append(c.Groups[:idx], c.Groups[idx+1:]...)
	for i := range c.Repositories {
		if c.Repositories[i].GroupID == id {
			c.Repositories[i].GroupID = ""
		}
	}
	return true
}

// newGroupID генерирует уникальный строковый идентификатор группы.
func (c *Config) newGroupID() (string, error) {
	var buf [8]byte
	for {
		if _, err := rand.Read(buf[:]); err != nil {
			return "", fmt.Errorf("cannot generate group id: %w", err)
		}
		id := "grp-" + hex.EncodeToString(buf[:])
		if c.GroupIndexByID(id) < 0 {
			return id, nil
		}
	}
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
