package profiles

import (
	"context"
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

func TestDailyTopResetsAtUTCMidnight(t *testing.T) {
	store, err := New("", nil)
	if err != nil {
		t.Fatal(err)
	}
	day1 := time.Date(2026, 12, 19, 23, 59, 0, 0, time.UTC)
	now := day1
	store.clock = func() time.Time { return now }
	a := store.Create("A", 0)
	b := store.Create("B", 1)
	store.RecordGame(game.GameResult{ProfileID: a.ID, Name: "A", Skin: 0, Score: 500})
	store.RecordGame(game.GameResult{ProfileID: b.ID, Name: "B", Skin: 1, Score: 300})
	top := store.TopScores(10)
	if len(top) != 2 || top[0].Name != "A" || top[0].DailyBestScore != 500 {
		t.Fatalf("day1 top = %+v", top)
	}

	// Just after 00:00 UTC the daily leaderboard is empty, even within the
	// short top cache TTL, while personal all-time bests remain.
	now = time.Date(2026, 12, 20, 0, 1, 0, 0, time.UTC)
	top = store.TopScores(10)
	if len(top) != 0 {
		t.Fatalf("day2 top before any games = %+v, want empty", top)
	}
	pa, ok := store.Get(a.ID)
	if !ok || pa.BestScore != 500 || pa.DailyBestScore != 0 {
		t.Fatalf("profile after reset = %+v, want all-time 500 and daily 0", pa)
	}

	store.RecordGame(game.GameResult{ProfileID: a.ID, Name: "A", Skin: 0, Score: 100})
	store.RecordGame(game.GameResult{ProfileID: b.ID, Name: "B", Skin: 1, Score: 700})
	store.topAt = time.Now().Add(-topCacheTTL) // let the short top cache expire
	top = store.TopScores(10)
	if len(top) != 2 || top[0].Name != "B" || top[0].DailyBestScore != 700 || top[1].DailyBestScore != 100 {
		t.Fatalf("day2 top = %+v", top)
	}
	if top[0].BestScore != 700 {
		t.Fatalf("all-time best not updated: %+v", top[0])
	}
}

func TestDailyTopClearedOnServerRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.json")
	store, err := New(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	store.clock = func() time.Time { return day }
	p := store.Create("Player", 0)
	store.RecordGame(game.GameResult{ProfileID: p.ID, Name: "Player", Skin: 0, Score: 800})
	if top := store.TopScores(10); len(top) != 1 || top[0].DailyBestScore != 800 {
		t.Fatalf("before restart top = %+v", top)
	}
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}

	// A restart on the same UTC day must still clear the daily top.
	restarted, err := New(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	restarted.clock = func() time.Time { return day }
	if top := restarted.TopScores(10); len(top) != 0 {
		t.Fatalf("after restart top = %+v, want empty", top)
	}
	got, ok := restarted.Get(p.ID)
	if !ok || got.DailyBestScore != 0 || got.DailyDay != "" || got.BestScore != 800 {
		t.Fatalf("profile after restart = %+v, want daily cleared and all-time 800", got)
	}
}

func TestDailyTopIncludesBotsAndKeepsThemEphemeral(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.json")
	store, err := New(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	store.clock = func() time.Time { return day }
	human := store.Create("Human", 0)
	botA := uint32(0x80000000)
	botB := uint32(0x80000001)

	store.RecordGame(game.GameResult{ProfileID: human.ID, Name: "Human", Skin: 0, Score: 500})
	store.RecordGame(game.GameResult{ProfileID: botA, Name: "Super", Skin: 2, Score: 900})
	store.RecordGame(game.GameResult{
		ProfileID:       botB,
		Name:            "Hunter",
		Skin:            3,
		Score:           200,
		KillerProfileID: human.ID,
		KillerName:      "Human",
		KillerSkin:      0,
	})
	// A bot kill is credited to the bot's daily-top row too.
	store.RecordGame(game.GameResult{
		ProfileID:       human.ID,
		Name:            "Human",
		Skin:            0,
		Score:           300,
		KillerProfileID: botA,
		KillerName:      "Super",
		KillerSkin:      2,
	})

	top := store.TopScores(10)
	if len(top) != 3 || top[0].Name != "Super" || top[0].DailyBestScore != 900 ||
		top[0].Kills != 1 || top[1].Name != "Human" || top[1].DailyBestScore != 500 ||
		top[1].Kills != 1 || top[2].Name != "Hunter" || top[2].DailyBestScore != 200 {
		t.Fatalf("daily top with bots = %+v", top)
	}
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.clock = func() time.Time { return day }
	if top := reloaded.TopScores(10); len(top) != 0 {
		t.Fatalf("after restart top = %+v, want empty", top)
	}
	if _, ok := reloaded.Get(botA); ok {
		t.Fatal("ephemeral bot profile was persisted")
	}
	if got, ok := reloaded.Get(human.ID); !ok || got.BestScore != 500 {
		t.Fatalf("human profile after restart = %+v ok=%v", got, ok)
	}
}

func TestLiveBotScoreUpdatesDailyTopWithoutCountingGame(t *testing.T) {
	store, err := New("", nil)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	store.clock = func() time.Time { return day }
	botID := uint32(0x80000002)
	store.RecordGame(game.GameResult{
		ProfileID: botID, Name: "LiveSuper", Skin: 4, Score: 1200, Live: true,
	})
	p, ok := store.Get(botID)
	if !ok || p.Games != 0 || p.DailyBestScore != 1200 || p.Name != "LiveSuper" {
		t.Fatalf("live bot profile = %+v ok=%v", p, ok)
	}
	if top := store.TopScores(10); len(top) != 1 || top[0].Name != "LiveSuper" || top[0].DailyBestScore != 1200 {
		t.Fatalf("live bot top = %+v", top)
	}
	store.RecordGame(game.GameResult{
		ProfileID: botID, Name: "LiveSuper", Skin: 4, Score: 900, Live: true,
	})
	p, _ = store.Get(botID)
	if p.DailyBestScore != 1200 || p.Games != 0 {
		t.Fatalf("live bot after lower update = %+v, want daily 1200 games 0", p)
	}
	store.RecordGame(game.GameResult{
		ProfileID: botID, Name: "LiveSuper", Skin: 4, Score: 1800, Live: true,
	})
	p, _ = store.Get(botID)
	if p.DailyBestScore != 1800 || p.Games != 0 {
		t.Fatalf("live bot after raise = %+v, want daily 1800 games 0", p)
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

func TestRecordGameIsAsyncWhileRunning(t *testing.T) {
	store, _ := New("", nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { store.Run(ctx); close(done) }()
	for !store.running.Load() {
		time.Sleep(time.Millisecond)
	}
	p := store.Create("Async", 1)
	store.RecordGame(game.GameResult{ProfileID: p.ID, Name: "Async", Skin: 1, Score: 70})
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got, _ := store.Get(p.ID); got.Games == 1 && got.BestScore == 70 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("queued result was not applied")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
}

func TestBotResultsDoNotDirtyTheStore(t *testing.T) {
	store, _ := New("", nil)
	store.mu.Lock()
	store.dirty = false
	before := store.version
	store.mu.Unlock()
	store.RecordGame(game.GameResult{ProfileID: 0x80000001, Name: "Bot", Score: 400, KillerProfileID: 0x80000002})
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.dirty {
		t.Fatal("bot-only result marked the store for a disk flush")
	}
	if store.version == before {
		t.Fatal("bot result did not invalidate the top list")
	}
}

func TestPruneDropsExpiredProfiles(t *testing.T) {
	store, _ := New("", nil)
	old := store.Create("Old", 1)
	fresh := store.Create("Fresh", 2)
	store.mu.Lock()
	store.profiles[old.ID].UpdatedAt = time.Now().Add(-profileRetention - time.Hour).Unix()
	store.mu.Unlock()
	store.prune(time.Now())
	if _, ok := store.Get(old.ID); ok {
		t.Fatal("expired profile kept")
	}
	if _, ok := store.Get(fresh.ID); !ok {
		t.Fatal("fresh profile pruned")
	}
}
