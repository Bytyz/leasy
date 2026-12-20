// Command bench drives an in-process arena with N fake connected players.
// It measures the server simulation + snapshot cost without browser clients
// or a real network. Use cmd/loadbot for the WebSocket path.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"runtime/pprof"
	"sync/atomic"
	"time"

	"leasy/server/internal/game"
	"leasy/server/internal/protocol"
)

type discardConn struct {
	messages atomic.Uint64
	bytes    atomic.Uint64
}

func (c *discardConn) TrySend(data []byte) bool {
	c.messages.Add(1)
	c.bytes.Add(uint64(len(data)))
	if protocol.IsPooled(data) {
		protocol.PutBuffer(data) // what the real connection writer does
	}
	return true
}

func (c *discardConn) Close() {}

func main() {
	players := flag.Int("players", 1000, "number of fake players")
	radius := flag.Float64("arena-radius", 16000, "arena radius")
	duration := flag.Duration("duration", 15*time.Second, "measurement duration")
	inputRate := flag.Int("input-rate", 30, "input messages per player per second")
	bots := flag.Int("bots", 0, "AI snakes; production runs 150 (main) and 3 (super arena)")
	cpuProfile := flag.String("cpuprofile", "", "write a CPU profile here (usable as cmd/game/default.pgo)")
	flag.Parse()
	if *cpuProfile != "" {
		f, err := os.Create(*cpuProfile)
		if err != nil {
			log.Fatal(err)
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			log.Fatal(err)
		}
		defer pprof.StopCPUProfile()
	}

	cfg := game.DefaultConfig()
	cfg.MaxPlayers = *players
	cfg.Bots = *bots
	cfg.ArenaRadius = *radius
	cfg.Seed = 42
	cfg.Validate()

	arena := game.NewArena(cfg, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go arena.Run(ctx)

	conns := make([]*discardConn, *players)
	inputs := make([]*game.InputSlot, *players)
	for i := 0; i < *players; i++ {
		conn := &discardConn{}
		conns[i] = conn
		inputs[i] = &game.InputSlot{}
		arena.Post(game.Event{
			Type:  game.EventJoin,
			ID:    uint32(i + 1),
			Name:  fmt.Sprintf("Bench %d", i+1),
			Skin:  uint8(i % game.SkinCount),
			Conn:  conn,
			Input: inputs[i],
		})
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if arena.Stats().Players >= *players {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st := arena.Stats()
	log.Printf("joined: players=%d snakes=%d food=%d", st.Players, st.Snakes, st.Food)

	inputEvery := time.Second / time.Duration(*inputRate)
	if inputEvery < time.Millisecond {
		inputEvery = time.Millisecond
	}
	inputTicker := time.NewTicker(inputEvery)
	defer inputTicker.Stop()
	reportTicker := time.NewTicker(time.Second)
	defer reportTicker.Stop()
	respawnTicker := time.NewTicker(8 * time.Second)
	defer respawnTicker.Stop()

	start := time.Now()
	end := start.Add(*duration)
	var seq uint32
	lastSnapshots, lastBytes := uint64(0), uint64(0)
	lastReport := time.Now()

	for time.Now().Before(end) {
		select {
		case <-inputTicker.C:
			seq++
			t := time.Since(start).Seconds()
			for i := 0; i < *players; i++ {
				angle := math.Sin(float64(i)*0.13+t*0.6) * 1.6
				boost := int64(t)%6 == 0 && i%10 == 0
				inputs[i].Store(seq, game.QuantizeInputAngle(angle), boost)
			}
		case <-respawnTicker.C:
			skin := uint8(0)
			for i := 0; i < *players; i++ {
				arena.Post(game.Event{
					Type: game.EventRespawn,
					ID:   uint32(i + 1),
					Skin: skin,
				})
			}
		case <-reportTicker.C:
			st = arena.Stats()
			var messages, bytes uint64
			for _, c := range conns {
				messages += c.messages.Load()
				bytes += c.bytes.Load()
			}
			dt := time.Since(lastReport).Seconds()
			mbps := float64(bytes-lastBytes) / dt / (1024 * 1024)
			log.Printf("players=%d snakes=%d food=%d tick=%.2fms p95=%.2fms p99=%.2fms messages=%d/s bytes=%.2fMB/s",
				st.Players, st.Snakes, st.Food, st.TickMS, st.TickP95MS, st.TickP99MS,
				int(float64(messages-lastSnapshots)/dt), mbps,
			)
			lastSnapshots, lastBytes, lastReport = messages, bytes, time.Now()
		}
	}

	cancel()
	st = arena.Stats()
	var totalMessages, totalBytes uint64
	for _, c := range conns {
		totalMessages += c.messages.Load()
		totalBytes += c.bytes.Load()
	}
	elapsed := time.Since(start).Seconds()
	log.Printf("done: tick=%.2fms avg=%.2fms p95=%.2fms p99=%.2fms messages=%d bytes=%.1fMB (%.2fMB/s)",
		st.TickMS, st.TickAvgMS, st.TickP95MS, st.TickP99MS,
		totalMessages, float64(totalBytes)/(1024*1024), float64(totalBytes)/(1024*1024)/elapsed,
	)
}
