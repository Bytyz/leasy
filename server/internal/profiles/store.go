// Package profiles stores lightweight guest profiles and daily records.
//
// The default backing store is a small JSON file. It is deliberately simple:
// one game node, at most a few thousand profiles, and a handful of writes per
// second. For multi-node deployments swap this package for PostgreSQL/Redis;
// the rest of the game only depends on game.PlayerStats.
//
// Profiles are created lazily: /api/join only hands out a signed profile ID,
// and the profile is stored when its first game finishes. Spamming /api/join
// therefore cannot grow the store.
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
	"sync/atomic"
	"time"

	"leasy/server/internal/game"
)

type Profile struct {
	ID             uint32 `json:"id"`
	Name           string `json:"name"`
	Skin           uint8  `json:"skin"`
	BestScore      uint32 `json:"bestScore"`
	Games          uint32 `json:"games"`
	Kills          uint32 `json:"kills"`
	DailyBestScore uint32 `json:"dailyBestScore,omitempty"`
	DailyDay       string `json:"dailyDay,omitempty"`
	CreatedAt      int64  `json:"createdAt"`
	UpdatedAt      int64  `json:"updatedAt"`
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

	// results queues finished games from the arena goroutine; Run applies
	// them right away on its own goroutine (S2/R6).
	results chan game.GameResult
	running atomic.Bool
	dropped atomic.Uint64

	topMu      sync.Mutex
	topCache   []Profile
	topN       int
	topVersion uint64
	topDay     string
	topAt      time.Time
	clock      func() time.Time
}

// Daily top scores reset at 00:00 UTC every day.
func utcDay(t time.Time) string { return t.UTC().Format("2006-01-02") }

// Bot profiles use IDs with the high bit set (the arena's bot ID range), which
// never collides with random 31-bit human profile IDs. They live only in
// memory: the daily leaderboard resets on restart anyway, and keeping them out
// of the file prevents an old bot identity's stats leaking into a new roster.
func isEphemeralBotProfile(id uint32) bool { return id&0x80000000 != 0 }

func (s *Store) currentDay() string {
	if s.clock == nil {
		return utcDay(time.Now())
	}
	return utcDay(s.clock())
}

// topCacheTTL bounds how often /api/records sorts the whole store.
const topCacheTTL = 5 * time.Second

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
		clock:    time.Now,
		results:  make(chan game.GameResult, 4096),
	}
	if path == "" {
		return s, nil
	}
	file, err := readFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		// A torn or corrupted file must not keep the server down: keep it for
		// inspection and fall back to the previous good copy.
		bad := fmt.Sprintf("%s.corrupt-%d", path, time.Now().Unix())
		_ = os.Rename(path, bad)
		logger.Error("profile store unreadable, trying backup", "err", err, "moved_to", bad)
		file, err = readFile(path + ".bak")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("profiles and backup unreadable: %w", err)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		// A crash between the two renames in Flush leaves only the backup.
		file, err = readFile(path + ".bak")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("profile backup unreadable: %w", err)
		}
	}
	for _, p := range file.Profiles {
		if p != nil && p.ID != 0 {
			if isEphemeralBotProfile(p.ID) {
				s.markDirtyLocked()
				continue
			}
			// Every server restart starts with a fresh daily leaderboard.
			if p.DailyBestScore != 0 || p.DailyDay != "" {
				p.DailyBestScore = 0
				p.DailyDay = ""
				s.markDirtyLocked()
			}
			s.profiles[p.ID] = p
		}
	}
	return s, nil
}

func readFile(path string) (fileData, error) {
	var file fileData
	data, err := os.ReadFile(path)
	if err != nil {
		return file, err
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return file, fmt.Errorf("parse %s: %w", path, err)
	}
	return file, nil
}

// NewID returns a fresh unused profile ID without storing anything.
func (s *Store) NewID() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.newIDLocked()
}

// RecordGame implements game.PlayerStats. It is called from the arena
// goroutine and must not block: the result is queued and applied by Run's
// goroutine immediately (milliseconds later), so /api/profile still sees new
// kills and games right away, while a Flush or top-list sort holding the
// store mutex can never stall a tick. Without a running Run (tests, tools)
// the result is applied synchronously.
func (s *Store) RecordGame(r game.GameResult) {
	if !s.running.Load() {
		s.applyResult(r)
		return
	}
	select {
	case s.results <- r:
	default:
		// Queue full (store stalled): count it rather than block the tick.
		if n := s.dropped.Add(1); n == 1 || n%1000 == 0 {
			s.logger.Warn("profile results dropped", "total", n)
		}
	}
}

// profileLocked returns the profile for id, creating or updating its public
// identity as needed. Caller holds s.mu.
func (s *Store) profileLocked(id uint32, name string, skin uint8) *Profile {
	p, ok := s.profiles[id]
	if !ok {
		p = &Profile{ID: id, CreatedAt: now()}
		s.profiles[id] = p
	}
	if name != "" {
		p.Name = name
		p.Skin = skin
	}
	p.UpdatedAt = now()
	return p
}

func (s *Store) applyScoreLocked(p *Profile, score uint32, day string) {
	if score > p.BestScore {
		p.BestScore = score
	}
	if score == 0 {
		return
	}
	if p.DailyDay != day {
		p.DailyDay = day
		p.DailyBestScore = 0
	}
	if score > p.DailyBestScore {
		p.DailyBestScore = score
	}
}

// changedLocked records a profile change: bot profiles live only in memory,
// so they only invalidate the cached top list; human profiles also need a
// flush to disk.
func (s *Store) changedLocked(id uint32) {
	if isEphemeralBotProfile(id) {
		s.version++
		return
	}
	s.markDirtyLocked()
}

func (s *Store) applyResult(r game.GameResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	day := s.currentDay()
	if r.ProfileID != 0 {
		p := s.profileLocked(r.ProfileID, r.Name, r.Skin)
		if r.Live {
			// Still-alive bots publish their current score so long-lived
			// super bots are visible in the daily top before they die.
			if r.Score > 0 {
				if p.DailyDay != day {
					p.DailyDay = day
					p.DailyBestScore = 0
				}
				if r.Score > p.DailyBestScore {
					p.DailyBestScore = r.Score
					s.changedLocked(p.ID)
				}
			}
			return
		}
		p.Games++
		s.applyScoreLocked(p, r.Score, day)
		s.changedLocked(p.ID)
	}
	if r.KillerProfileID != 0 && r.KillerProfileID != r.ProfileID {
		killer := s.profileLocked(r.KillerProfileID, r.KillerName, r.KillerSkin)
		killer.Kills++
		s.changedLocked(killer.ID)
	}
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
	// A join keeps the profile alive for pruning (see prune); refreshing
	// the timestamp once a day is enough and avoids a flush per join.
	if changed || now()-p.UpdatedAt > 24*3600 {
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
		killer, ok := s.profiles[killerProfileID]
		if !ok {
			killer = &Profile{ID: killerProfileID, CreatedAt: now()}
			s.profiles[killerProfileID] = killer
		}
		killer.Kills++
		killer.UpdatedAt = now()
		s.markDirtyLocked()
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
	s.applyScoreLocked(p, score, s.currentDay())
	p.UpdatedAt = now()
	s.markDirtyLocked()
	return p.BestScore, newRecord
}

// TopScores returns the n best daily profiles for the current UTC day.
// Results are cached for a few seconds so that an unauthenticated endpoint
// cannot make the server sort the whole store on every request.
func (s *Store) TopScores(n int) []Profile {
	if n <= 0 {
		return nil
	}
	day := s.currentDay()
	s.mu.Lock()
	ver := s.version
	s.mu.Unlock()
	s.topMu.Lock()
	defer s.topMu.Unlock()
	if s.topCache != nil && s.topDay == day && n <= s.topN &&
		(ver == s.topVersion || time.Since(s.topAt) < topCacheTTL) {
		out := s.topCache
		if len(out) > n {
			out = out[:n]
		}
		return append([]Profile(nil), out...)
	}
	s.topN = max(n, 10)
	top, ver := s.computeTop(s.topN, day)
	s.topCache, s.topVersion, s.topDay, s.topAt = top, ver, day, time.Now()
	if len(top) > n {
		top = top[:n]
	}
	return append([]Profile(nil), top...)
}

func (s *Store) computeTop(n int, day string) ([]Profile, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]Profile, 0, len(s.profiles))
	changed := false
	for _, p := range s.profiles {
		// Once a new UTC day starts, yesterday's scores are cleared.
		if p.DailyDay != day {
			if p.DailyBestScore != 0 || p.DailyDay != "" {
				p.DailyBestScore = 0
				p.DailyDay = day
				changed = true
			}
			continue
		}
		if p.DailyBestScore > 0 {
			list = append(list, copyProfile(p))
		}
	}
	if changed {
		s.markDirtyLocked()
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].DailyBestScore != list[j].DailyBestScore {
			return list[i].DailyBestScore > list[j].DailyBestScore
		}
		if list[i].Kills != list[j].Kills {
			return list[i].Kills > list[j].Kills
		}
		return list[i].Name < list[j].Name
	})
	if len(list) > n {
		list = list[:n]
	}
	return list, s.version
}

// profileRetention matches the profile token lifetime (180 days, renewed on
// every join): a profile untouched for longer can no longer be claimed.
const profileRetention = 180 * 24 * time.Hour

func (s *Store) Run(ctx context.Context) {
	s.running.Store(true)
	defer s.running.Store(false)
	flushes := make(chan struct{}, 1)
	flushDone := make(chan struct{})
	// Disk writes run on their own goroutine so queued results keep being
	// applied while a flush is in progress.
	go func() {
		defer close(flushDone)
		for range flushes {
			if err := s.Flush(); err != nil {
				s.logger.Error("profile flush failed", "err", err)
			}
		}
	}()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	pruneTicker := time.NewTicker(time.Hour)
	defer pruneTicker.Stop()
	s.prune(time.Now())
	for {
		select {
		case <-ctx.Done():
			close(flushes)
			<-flushDone
			s.drainResults()
			_ = s.Flush()
			return
		case r := <-s.results:
			s.applyResult(r)
		case <-ticker.C:
			select {
			case flushes <- struct{}{}:
			default: // previous flush still running
			}
		case t := <-pruneTicker.C:
			s.prune(t)
		}
	}
}

func (s *Store) drainResults() {
	for {
		select {
		case r := <-s.results:
			s.applyResult(r)
		default:
			return
		}
	}
}

// prune deletes human profiles not updated within profileRetention: their
// tokens have expired, so nobody can use them any more, and without this the
// store grows forever with one-off visitors.
func (s *Store) prune(t time.Time) {
	cutoff := t.Add(-profileRetention).Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	for id, p := range s.profiles {
		if !isEphemeralBotProfile(id) && p.UpdatedAt != 0 && p.UpdatedAt < cutoff {
			delete(s.profiles, id)
			removed++
		}
	}
	if removed > 0 {
		s.markDirtyLocked()
		s.logger.Info("pruned stale profiles", "count", removed)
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
		if isEphemeralBotProfile(p.ID) {
			continue
		}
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
	if err := writeDurable(s.path, data); err != nil {
		return err
	}
	s.mu.Lock()
	if s.version == ver {
		s.dirty = false
	}
	s.mu.Unlock()
	return nil
}

// writeDurable replaces path with data so that a crash at any point leaves
// either the old or the new content: write + fsync a temp file, keep the
// previous file as .bak, rename into place and fsync the directory.
func writeDurable(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		_ = os.Remove(path + ".bak")
		if err := os.Link(path, path+".bak"); err != nil {
			// Filesystems without hard links: fall back to a copy.
			if old, rerr := os.ReadFile(path); rerr == nil {
				_ = os.WriteFile(path+".bak", old, 0o600)
			}
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		// Windows can refuse rename over an existing file.
		_ = os.Remove(path)
		if err2 := os.Rename(tmp, path); err2 != nil {
			return err2
		}
	}
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		_ = dir.Sync()
		dir.Close()
	}
	return nil
}
