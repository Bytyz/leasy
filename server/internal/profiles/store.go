// Package profiles stores lightweight guest profiles and all-time records.
//
// The default backing store is a small JSON file. It is deliberately simple:
// one game node, at most a few thousand profiles, and a handful of writes per
// second. For multi-node deployments swap this package for PostgreSQL/Redis;
// the rest of the game only depends on PlayerDied/RecordKill.
package profiles

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type Profile struct {
	ID        uint32 `json:"id"`
	Name      string `json:"name"`
	Skin      uint8  `json:"skin"`
	BestScore uint32 `json:"bestScore"`
	Games     uint32 `json:"games"`
	Kills     uint32 `json:"kills"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type fileData struct {
	Version  int        `json:"version"`
	Profiles []*Profile `json:"profiles"`
}

type Store struct {
	mu       sync.Mutex
	flushMu  sync.Mutex
	path     string
	logger   *slog.Logger
	profiles map[uint32]*Profile
	dirty    bool
	version  uint64
}

func (s *Store) markDirtyLocked() {
	s.dirty = true
	s.version++
}

func New(path string, logger *slog.Logger) (*Store, error) {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Store{
		path:     path,
		logger:   logger,
		profiles: make(map[uint32]*Profile),
	}
	if path == "" {
		return s, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var file fileData
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse profiles: %w", err)
	}
	for _, p := range file.Profiles {
		if p != nil && p.ID != 0 {
			s.profiles[p.ID] = p
		}
	}
	return s, nil
}

func now() int64 { return time.Now().Unix() }

func copyProfile(p *Profile) Profile {
	if p == nil {
		return Profile{}
	}
	return *p
}

func (s *Store) Create(name string, skin uint8) Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := &Profile{
		ID:        s.newIDLocked(),
		Name:      name,
		Skin:      skin,
		CreatedAt: now(),
		UpdatedAt: now(),
	}
	s.profiles[p.ID] = p
	s.markDirtyLocked()
	return copyProfile(p)
}

func (s *Store) newIDLocked() uint32 {
	for {
		var b [4]byte
		_, _ = rand.Read(b[:])
		id := binary.LittleEndian.Uint32(b[:]) & 0x7fffffff
		if id == 0 {
			continue
		}
		if _, exists := s.profiles[id]; !exists {
			return id
		}
	}
}

func (s *Store) Get(id uint32) (Profile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.profiles[id]
	return copyProfile(p), ok
}

// Identify updates the public identity of a profile. Returns false if the
// profile no longer exists (for example after deleting the data file).
func (s *Store) Identify(id uint32, name string, skin uint8) (Profile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.profiles[id]
	if !ok {
		return Profile{}, false
	}
	changed := false
	if name != "" && p.Name != name {
		p.Name = name
		changed = true
	}
	if p.Skin != skin {
		p.Skin = skin
		changed = true
	}
	if changed {
		p.UpdatedAt = now()
		s.markDirtyLocked()
	}
	return copyProfile(p), true
}

// Upsert is used when a valid profile token points at a missing profile
// (data file restored from an older backup). The old ID is preserved.
func (s *Store) Upsert(id uint32, name string, skin uint8) Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.profiles[id]
	if !ok {
		p = &Profile{ID: id, CreatedAt: now()}
		s.profiles[id] = p
	}
	if name != "" {
		p.Name = name
	}
	p.Skin = skin
	p.UpdatedAt = now()
	s.markDirtyLocked()
	return copyProfile(p)
}

// PlayerDied records a finished game and returns the best score and whether
// this game set a new record. It also credits a human killer.
func (s *Store) PlayerDied(profileID uint32, score uint32, killerProfileID uint32) (best uint32, newRecord bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if killerProfileID != 0 && killerProfileID != profileID {
		if killer, ok := s.profiles[killerProfileID]; ok {
			killer.Kills++
			killer.UpdatedAt = now()
			s.markDirtyLocked()
		}
	}
	p, ok := s.profiles[profileID]
	if !ok {
		return score, false
	}
	p.Games++
	if score > p.BestScore {
		p.BestScore = score
		newRecord = true
	}
	p.UpdatedAt = now()
	s.markDirtyLocked()
	return p.BestScore, newRecord
}

func (s *Store) TopScores(n int) []Profile {
	if n <= 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]Profile, 0, len(s.profiles))
	for _, p := range s.profiles {
		if p.BestScore > 0 {
			list = append(list, copyProfile(p))
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].BestScore != list[j].BestScore {
			return list[i].BestScore > list[j].BestScore
		}
		return list[i].Kills > list[j].Kills
	})
	if len(list) > n {
		list = list[:n]
	}
	return list
}

func (s *Store) Run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = s.Flush()
			return
		case <-ticker.C:
			if err := s.Flush(); err != nil {
				s.logger.Error("profile flush failed", "err", err)
			}
		}
	}
}

func (s *Store) Flush() error {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	if s.path == "" {
		s.mu.Lock()
		s.dirty = false
		s.mu.Unlock()
		return nil
	}
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	file := fileData{Version: 1, Profiles: make([]*Profile, 0, len(s.profiles))}
	for _, p := range s.profiles {
		cp := copyProfile(p)
		file.Profiles = append(file.Profiles, &cp)
	}
	ver := s.version
	s.mu.Unlock()

	data, err := json.Marshal(file)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		// Windows can refuse rename over an existing file.
		_ = os.Remove(s.path)
		if err2 := os.Rename(tmp, s.path); err2 != nil {
			return err2
		}
	}
	s.mu.Lock()
	if s.version == ver {
		s.dirty = false
	}
	s.mu.Unlock()
	return nil
}
