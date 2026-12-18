package profiles

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"leasy/server/internal/game"
)

func TestProfileLifecycleAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.json")
	store, err := New(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := store.Create("Тест", 3)
	if p.ID == 0 {
		t.Fatal("profile id is zero")
	}
	if _, ok := store.Identify(p.ID, "Новое имя", 5); !ok {
		t.Fatal("identify failed")
	}
	best, record := store.PlayerDied(p.ID, 1200, 0)
	if best != 1200 || !record {
		t.Fatalf("best=%d record=%v", best, record)
	}
	best, record = store.PlayerDied(p.ID, 900, 0)
	if best != 1200 || record {
		t.Fatalf("best=%d record=%v", best, record)
	}
	store.PlayerDied(999, 300, p.ID) // ghost victim, killer is real
	got, ok := store.Get(p.ID)
	if !ok {
		t.Fatal("profile missing")
	}
	if got.Name != "Новое имя" || got.Skin != 5 || got.BestScore != 1200 || got.Games != 2 || got.Kills != 1 {
		t.Fatalf("profile = %+v", got)
	}
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}

	reloaded, err := New(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, ok = reloaded.Get(p.ID)
	if !ok || got.BestScore != 1200 || got.Name != "Новое имя" {
		t.Fatalf("reloaded = %+v ok=%v", got, ok)
	}
}

func TestTopScores(t *testing.T) {
	store, err := New("", nil)
	if err != nil {
		t.Fatal(err)
	}
	a := store.Create("A", 0)
	b := store.Create("B", 1)
	c := store.Create("C", 2)
	store.PlayerDied(a.ID, 100, 0)
	store.PlayerDied(b.ID, 300, 0)
	store.PlayerDied(c.ID, 300, 0)
	store.Identify(b.ID, "B", 1)
	store.PlayerDied(999, 500, b.ID) // B gets a kill
	top := store.TopScores(10)
	if len(top) != 3 {
		t.Fatalf("top = %+v", top)
	}
	if top[0].Name != "B" || top[0].BestScore != 300 || top[0].Kills != 1 {
		t.Fatalf("top[0] = %+v", top[0])
	}
}

func TestJoinSpamDoesNotGrowStore(t *testing.T) {
	store, err := New("", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		store.NewID()
	}
	if len(store.profiles) != 0 {
		t.Fatalf("NewID stored %d profiles", len(store.profiles))
	}
	id := store.NewID()
	store.RecordGame(game.GameResult{ProfileID: id, Name: "Late", Skin: 2, Score: 500})
	p, ok := store.Get(id)
	if !ok || p.Name != "Late" || p.BestScore != 500 || p.Games != 1 {
		t.Fatalf("lazy profile = %+v ok=%v", p, ok)
	}

	// A killer gets credit even when their own profile has not been stored yet.
	killerID := store.NewID()
	victimID := store.NewID()
	store.RecordGame(game.GameResult{
		ProfileID:       victimID,
		Name:            "Victim",
		Skin:            3,
		Score:           250,
		KillerProfileID: killerID,
		KillerName:      "Killer",
		KillerSkin:      4,
	})
	killer, ok := store.Get(killerID)
	if !ok || killer.Name != "Killer" || killer.Skin != 4 || killer.Kills != 1 || killer.Games != 0 {
		t.Fatalf("lazy killer profile = %+v ok=%v", killer, ok)
	}
	store.RecordGame(game.GameResult{ProfileID: victimID, Name: "Victim", Skin: 3, Score: 300})
	victim, ok := store.Get(victimID)
	if !ok || victim.Games != 2 || victim.BestScore != 300 {
		t.Fatalf("victim profile = %+v ok=%v", victim, ok)
	}
	// The killer's own finished game keeps the credited kill and sets identity.
	store.RecordGame(game.GameResult{ProfileID: killerID, Name: "Killer", Skin: 4, Score: 900})
	killer, _ = store.Get(killerID)
	if killer.Kills != 1 || killer.Games != 1 || killer.BestScore != 900 {
		t.Fatalf("killer after own game = %+v", killer)
	}
	// Kill-only results (human killed a bot: no victim profile) still credit.
	store.RecordGame(game.GameResult{KillerProfileID: killerID, KillerName: "Killer", KillerSkin: 4})
	killer, _ = store.Get(killerID)
	if killer.Kills != 2 || killer.Games != 1 {
		t.Fatalf("killer after bot kill = %+v", killer)
	}
}

func TestCorruptFileFallsBackToBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.json")
	store, _ := New(path, nil)
	p := store.Create("Keep", 1)
	store.PlayerDied(p.ID, 700, 0)
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}
	store.PlayerDied(p.ID, 800, 0)
	if err := store.Flush(); err != nil { // previous version becomes .bak
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{truncated"), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(path, nil)
	if err != nil {
		t.Fatalf("server would not start on a corrupt file: %v", err)
	}
	if got, ok := reloaded.Get(p.ID); !ok || got.BestScore != 700 {
		t.Fatalf("backup not used: %+v ok=%v", got, ok)
	}
}

func TestTopScoresCached(t *testing.T) {
	store, _ := New("", nil)
	a := store.Create("A", 0)
	store.PlayerDied(a.ID, 100, 0)
	if top := store.TopScores(10); len(top) != 1 {
		t.Fatalf("top = %+v", top)
	}
	b := store.Create("B", 0)
	store.PlayerDied(b.ID, 900, 0)
	// Within the TTL the cached answer is served even though data changed.
	if top := store.TopScores(10); len(top) != 1 {
		t.Fatalf("cache bypassed: %+v", top)
	}
	store.topAt = time.Now().Add(-topCacheTTL)
	if top := store.TopScores(10); len(top) != 2 || top[0].Name != "B" {
		t.Fatalf("stale cache after TTL: %+v", top)
	}
}
