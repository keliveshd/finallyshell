package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Store keeps the AI sessions in one JSON file in the user's config
// directory, the way the rest of FinallyShell keeps its state.
type Store struct {
	path string
}

// NewStore returns the store whose file is sessions.json in dir.
func NewStore(dir string) *Store {
	return &Store{path: filepath.Join(dir, "ai-sessions.json")}
}

// Path is where the sessions are written.
func (s *Store) Path() string {
	return s.path
}

type storeFile struct {
	Version  int        `json:"version"`
	Sessions []*Session `json:"sessions"`
}

const storeVersion = 1

// Load reads the sessions, newest first. A missing file is an empty
// list; a broken one is moved aside so the user does not lose it
// silently, and the error is returned.
func (s *Store) Load() ([]*Session, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f storeFile
	if err := json.Unmarshal(data, &f); err != nil {
		aside := s.path + ".broken-" + time.Now().Format("20060102-150405")
		if renameErr := os.Rename(s.path, aside); renameErr == nil {
			return nil, fmt.Errorf("ai sessions unreadable, moved to %s: %w", aside, err)
		}
		return nil, fmt.Errorf("ai sessions unreadable: %w", err)
	}
	out := make([]*Session, 0, len(f.Sessions))
	for _, sess := range f.Sessions {
		if sess == nil || sess.ID == "" {
			continue
		}
		out = append(out, sess)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

// Save writes the sessions, through a temporary file in the same
// directory so a crash never leaves half a file.
func (s *Store) Save(sessions []*Session) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(storeFile{Version: storeVersion, Sessions: sessions}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), "ai-sessions-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpName, s.path)
}

// NewSession starts a conversation with an id and a title taken from the
// first line of the opening request.
func NewSession(id string, at time.Time) *Session {
	return &Session{ID: id, Title: "", CreatedAt: at, UpdatedAt: at}
}

// TitleFrom makes a session title from the first line of text, capped at
// 40 runes.
func TitleFrom(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		runes := []rune(line)
		if len(runes) > 40 {
			runes = append(runes[:40], '…')
		}
		return string(runes)
	}
	return ""
}
