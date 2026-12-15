// Loadbot connects N synthetic players to a running server. It is a smoke
// test for the networking path and will grow into the 1000 CCU benchmark.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"leasy/server/internal/game"
	"leasy/server/internal/protocol"
)

type joinResponse struct {
	Token    string `json:"token"`
	PlayerID uint32 `json:"playerId"`
	WSPath   string `json:"wsPath"`
}

type counters struct {
	connected atomic.Int64
	msgs      atomic.Int64
	bytes     atomic.Int64
	errors    atomic.Int64
}

func main() {
	baseURL := flag.String("url", "http://127.0.0.1:8080", "server base URL")
	n := flag.Int("n", 50, "number of bots")
	rate := flag.Int("rate", 50, "bots started per second")
	duration := flag.Duration("duration", 20*time.Second, "test duration after ramp")
	prefix := flag.String("prefix", "LoadBot", "bot name prefix")
	flag.Parse()

	httpClient := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        2000,
			MaxIdleConnsPerHost: 2000,
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var c counters
	var wg sync.WaitGroup

	start := time.Now()
	for i := 0; i < *n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := runBot(ctx, httpClient, *baseURL, i, fmt.Sprintf("%s %d", *prefix, i+1), uint8(i), &c); err != nil {
				c.errors.Add(1)
				if c.errors.Load() <= 5 {
					log.Printf("bot %d: %v", i, err)
				}
			}
		}(i)
		if *rate > 0 {
			time.Sleep(time.Second / time.Duration(*rate))
		}
	}
	rampTime := time.Since(start)
	log.Printf("ramp: %d bots in %s, connected=%d", *n, rampTime.Round(time.Millisecond), c.connected.Load())

	select {
	case <-time.After(*duration):
	case <-ctx.Done():
	}
	cancel()
	wg.Wait()

	elapsed := time.Since(start).Seconds()
	mb := float64(c.bytes.Load()) / (1024 * 1024)
	log.Printf("done: bots=%d connected=%d msgs=%d bytes=%.2fMB errors=%d",
		*n, c.connected.Load(), c.msgs.Load(), mb, c.errors.Load())
	if elapsed > 0 {
		log.Printf("throughput: %.2f MB/s total, %.1f kbit/s per bot",
			mb/elapsed,
			(mb*1024*8/elapsed)/math.Max(1, float64(*n)),
		)
	}
}

// fakeIP gives each bot its own address via X-Real-IP so per-IP limits do not
// throttle a local load test. The server only honours the header from a
// trusted proxy (loopback by default), i.e. when loadbot runs on the same
// host as the game server; through Caddy the header is overwritten.
var spoofIPs = flag.Bool("spoof-ips", true, "send a distinct X-Real-IP per bot (honoured only from loopback)")

func fakeIP(i int) string {
	return fmt.Sprintf("10.%d.%d.%d", (i>>16)&255, (i>>8)&255, i&255)
}

func runBot(ctx context.Context, client *http.Client, baseURL string, index int, name string, skin uint8, c *counters) error {
	body, _ := json.Marshal(map[string]any{"name": name, "skin": int(skin % 12)})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/join", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	ip := ""
	if *spoofIPs {
		ip = fakeIP(index + 1)
		req.Header.Set("X-Real-IP", ip)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("join: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("join status %d", resp.StatusCode)
	}
	var join joinResponse
	if err := json.NewDecoder(resp.Body).Decode(&join); err != nil {
		return fmt.Errorf("join decode: %w", err)
	}

	wsURL := strings.Replace(baseURL, "http://", "ws://", 1)
	wsURL = strings.Replace(wsURL, "https://", "wss://", 1)
	wsURL = strings.TrimRight(wsURL, "/") + join.WSPath

	dialCtx, dialCancel := context.WithTimeout(ctx, 10*time.Second)
	hdr := http.Header{}
	if ip != "" {
		hdr.Set("X-Real-IP", ip)
	}
	conn, _, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{HTTPHeader: hdr})
	dialCancel()
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	hello := protocol.New(protocol.MsgHello)
	hello.U8(protocol.ProtocolVersion)
	hello.Str16(join.Token)
	if err := conn.Write(ctx, websocket.MessageBinary, hello.B); err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")
	c.connected.Add(1)
	defer c.connected.Add(-1)

	botCtx, botCancel := context.WithCancel(ctx)
	defer botCancel()

	var botWG sync.WaitGroup
	botWG.Add(1)
	go func() {
		defer botWG.Done()
		for {
			readCtx, cancel := context.WithTimeout(botCtx, 20*time.Second)
			typ, data, err := conn.Read(readCtx)
			cancel()
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				c.msgs.Add(1)
				c.bytes.Add(int64(len(data)))
			}
		}
	}()

	botWG.Add(1)
	go func() {
		defer botWG.Done()
		ticker := time.NewTicker(33 * time.Millisecond)
		defer ticker.Stop()
		ping := time.NewTicker(time.Second)
		defer ping.Stop()
		respawn := time.NewTicker(10 * time.Second)
		defer respawn.Stop()
		seq := uint32(0)
		start := time.Now()
		phase := float64(join.PlayerID%360) * math.Pi / 180
		for {
			select {
			case <-botCtx.Done():
				return
			case <-ticker.C:
				seq++
				t := time.Since(start).Seconds()
				angle := phase + math.Sin(t*0.7)*1.4 + t*0.15
				boost := int64(t)%7 < 1
				w := protocol.New(protocol.MsgInput)
				w.U32(seq)
				w.U16(game.QuantizeInputAngle(angle))
				if boost {
					w.U8(1)
				} else {
					w.U8(0)
				}
				wctx, cancel := context.WithTimeout(botCtx, 2*time.Second)
				_ = conn.Write(wctx, websocket.MessageBinary, w.B)
				cancel()
			case <-ping.C:
				w := protocol.New(protocol.MsgPing)
				w.F64(float64(time.Now().UnixMilli()))
				wctx, cancel := context.WithTimeout(botCtx, 2*time.Second)
				_ = conn.Write(wctx, websocket.MessageBinary, w.B)
				cancel()
			case <-respawn.C:
				w := protocol.New(protocol.MsgRespawn)
				w.U8(skin % 12)
				wctx, cancel := context.WithTimeout(botCtx, 2*time.Second)
				_ = conn.Write(wctx, websocket.MessageBinary, w.B)
				cancel()
			}
		}
	}()

	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Minute):
	}
	botCancel()
	_ = conn.Close(websocket.StatusNormalClosure, "done")
	botWG.Wait()
	return nil
}
