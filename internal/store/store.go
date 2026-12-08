// Package store persists learner profiles.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/diartnovosella2/skillpath-go/internal/profile"
)

// ErrNotFound is returned when no profile has the requested id.
var ErrNotFound = errors.New("profile not found")

// Store keeps profiles. Implementations must be safe for concurrent use.
type Store interface {
	// List returns all profiles, newest first.
	List(ctx context.Context) ([]profile.Profile, error)
	// Get returns a copy of the profile with the given id.
	Get(ctx context.Context, id string) (profile.Profile, error)
	// Create stores a new profile. Its ID must be set and unused.
	Create(ctx context.Context, p profile.Profile) error
	// Update loads the profile, calls fn on it and saves the result, all
	// under one lock, so concurrent updates are not lost. If fn returns an
	// error nothing is saved. fn must be quick: no network calls.
	Update(ctx context.Context, id string, fn func(*profile.Profile) error) (profile.Profile, error)
}

// File is a Store backed by a single JSON file. All profiles are kept in
// memory; every write rewrites the file atomically (temp file + rename), so a
// crash never leaves a half-written file behind.
type File struct {
	path string

	mu       sync.Mutex
	profiles map[string]profile.Profile
}

// fileFormat is the on-disk layout. The version leaves room for migrations.
type fileFormat struct {
	Version  int               `json:"version"`
	Profiles []profile.Profile `json:"profiles"`
}

// OpenFile loads the store at path, creating its directory if needed. A
// missing file is an empty store.
func OpenFile(path string) (*File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	f := &File{path: path, profiles: map[string]profile.Profile{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read store: %w", err)
	}
	var data fileFormat
	if err := json.Unmarshal(b, &data); err != nil {
		return nil, fmt.Errorf("decode store %s: %w", path, err)
	}
	for _, p := range data.Profiles {
		f.profiles[p.ID] = p
	}
	return f, nil
}

// List implements Store.
func (f *File) List(ctx context.Context) ([]profile.Profile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]profile.Profile, 0, len(f.profiles))
	for _, p := range f.profiles {
		c, err := clone(p)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b profile.Profile) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// Get implements Store.
func (f *File) Get(ctx context.Context, id string) (profile.Profile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.profiles[id]
	if !ok {
		return profile.Profile{}, fmt.Errorf("get %q: %w", id, ErrNotFound)
	}
	return clone(p)
}

// Create implements Store.
func (f *File) Create(ctx context.Context, p profile.Profile) error {
	if p.ID == "" {
		return errors.New("create profile: empty id")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.profiles[p.ID]; exists {
		return fmt.Errorf("create profile: id %q already exists", p.ID)
	}
	c, err := clone(p)
	if err != nil {
		return err
	}
	f.profiles[p.ID] = c
	if err := f.flush(); err != nil {
		delete(f.profiles, p.ID)
		return err
	}
	return nil
}

// Update implements Store.
func (f *File) Update(ctx context.Context, id string, fn func(*profile.Profile) error) (profile.Profile, error) {
	if err := ctx.Err(); err != nil {
		return profile.Profile{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	old, ok := f.profiles[id]
	if !ok {
		return profile.Profile{}, fmt.Errorf("update %q: %w", id, ErrNotFound)
	}
	p, err := clone(old)
	if err != nil {
		return profile.Profile{}, err
	}
	if err := fn(&p); err != nil {
		return profile.Profile{}, err
	}
	p.ID = id // fn may not move the profile
	f.profiles[id] = p
	if err := f.flush(); err != nil {
		f.profiles[id] = old
		return profile.Profile{}, err
	}
	return clone(p)
}

// flush writes all profiles to disk. The caller holds f.mu.
func (f *File) flush() error {
	data := fileFormat{Version: 1, Profiles: make([]profile.Profile, 0, len(f.profiles))}
	for _, p := range f.profiles {
		data.Profiles = append(data.Profiles, p)
	}
	slices.SortFunc(data.Profiles, func(a, b profile.Profile) int { return strings.Compare(a.ID, b.ID) })
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return fmt.Errorf("encode store: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(f.path), ".skillpath-*.tmp")
	if err != nil {
		return fmt.Errorf("write store: %w", err)
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return fmt.Errorf("write store: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync store: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close store: %w", err)
	}
	if err := os.Rename(tmp.Name(), f.path); err != nil {
		return fmt.Errorf("replace store: %w", err)
	}
	return nil
}

// clone deep-copies a profile so callers never share slices or pointers with
// the store. A JSON round trip is plenty fast for a handful of profiles and
// cannot forget a field.
func clone(p profile.Profile) (profile.Profile, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return profile.Profile{}, fmt.Errorf("clone profile: %w", err)
	}
	var c profile.Profile
	if err := json.Unmarshal(b, &c); err != nil {
		return profile.Profile{}, fmt.Errorf("clone profile: %w", err)
	}
	return c, nil
}
