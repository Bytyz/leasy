package game

import "testing"

func TestAllBotsSpawnWithStartMass30(t *testing.T) {
	if got := DefaultConfig().StartMass; got != 30 {
		t.Fatalf("default StartMass = %v, want 30", got)
	}
	cfg := testConfig()
	cfg.Bots = 150
	a := NewArena(cfg, nil)
	if len(a.botList) != 150 {
		t.Fatalf("bots = %d, want 150", len(a.botList))
	}
	check := func(phase string) {
		t.Helper()
		seen := 0
		for _, b := range a.botList {
			if b.Disabled {
				continue
			}
			s := a.snakes[b.ID]
			if s == nil {
				t.Fatalf("%s: bot %s has no snake", phase, b.Name)
			}
			if s.Mass != 30 {
				t.Fatalf("%s: bot %s (%s) mass = %v, want 30", phase, b.Name, b.Difficulty, s.Mass)
			}
			seen++
		}
		if seen != 150 {
			t.Fatalf("%s: checked %d bots, want 150", phase, seen)
		}
	}
	check("initial spawn")

	// Every bot respawn path (regular, smart, pro and super) must also start
	// from the same 30 mass as a fresh player.
	for _, b := range a.botList {
		a.removeSnake(b.ID)
		b.RespawnAt = a.tick
	}
	a.updateBots()
	check("respawn")
}
