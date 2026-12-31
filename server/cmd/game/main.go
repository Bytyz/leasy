package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"leasy/server/internal/game"
	"leasy/server/internal/profiles"
	"leasy/server/internal/transport"
)

func main() {
	cfg := game.DefaultConfig()
	addr := flag.String("addr", ":8090", "HTTP/WS listen address")
	flag.IntVar(&cfg.MaxPlayers, "max-players", cfg.MaxPlayers, "maximum connected players")
	flag.IntVar(&cfg.Bots, "bots", cfg.Bots, "total AI snakes: a few super bots, the rest rotate medium/smart/pro")
	flag.IntVar(&cfg.TickRate, "tick-rate", cfg.TickRate, "simulation ticks per second")
	flag.IntVar(&cfg.SnapshotRate, "snapshot-rate", cfg.SnapshotRate, "snapshots per second per player")
	flag.Float64Var(&cfg.ArenaRadius, "arena-radius", cfg.ArenaRadius, "arena radius in world units")
	flag.Float64Var(&cfg.ViewRadius, "view-radius", cfg.ViewRadius, "server-side area of interest radius")
	flag.Int64Var(&cfg.Seed, "seed", 0, "RNG seed (0 = time based)")
	profilePath := flag.String("profiles", "data/profiles.json", "profile store path (empty = memory only)")
	secretFile := flag.String("secret-file", "data/join.secret", "stable HMAC secret file when JOIN_SECRET is not set (empty = random per process)")
	pprofAddr := flag.String("pprof-addr", "", "optional pprof listen address, e.g. 127.0.0.1:6060")
	tOpts := transport.DefaultOptions()
	trustedProxies := flag.String("trusted-proxy-cidrs", "127.0.0.0/8,::1/128", "peers allowed to set X-Real-IP (comma-separated CIDRs)")
	allowedOrigins := flag.String("allowed-origins", "", "extra WebSocket Origin host patterns, comma-separated (same-origin is always allowed)")
	corsOrigins := flag.String("cors-origins", os.Getenv("CORS_ORIGINS"), "exact browser origins allowed to call /api cross-origin, comma-separated")
	flag.IntVar(&tOpts.MaxConnsPerIP, "max-conns-per-ip", tOpts.MaxConnsPerIP, "concurrent sockets per client IP (0 = unlimited)")
	flag.IntVar(&tOpts.JoinsPerMinute, "joins-per-minute", tOpts.JoinsPerMinute, "join requests per client IP per minute (0 = unlimited)")
	flag.Parse()

	if err := cfg.Validate(); err != nil {
		panic(err)
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	profileStore, err := profiles.New(*profilePath, logger)
	if err != nil {
		logger.Error("profile store failed", "err", err)
		os.Exit(1)
	}
	arena := game.NewArena(cfg, logger)
	arena.SetStatsSink(profileStore)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var crashed atomic.Bool
	go func() {
		if err := arena.Run(ctx); err != nil {
			// Shut down cleanly (profiles saved, clients told to reconnect),
			// then exit with an error so the supervisor restarts the server.
			logger.Error("arena stopped", "err", err)
			crashed.Store(true)
			cancel()
		}
	}()
	go profileStore.Run(ctx)

	if *pprofAddr != "" {
		go func() {
			logger.Info("pprof listening", "addr", *pprofAddr)
			if err := http.ListenAndServe(*pprofAddr, nil); err != nil {
				logger.Error("pprof server failed", "err", err)
			}
		}()
	}

	secret := []byte(strings.TrimSpace(os.Getenv("JOIN_SECRET")))
	if len(secret) == 0 && *secretFile != "" {
		var err error
		secret, err = loadOrCreateSecret(*secretFile)
		if err != nil {
			logger.Error("secret file failed", "err", err)
			os.Exit(1)
		}
	}
	if len(secret) > 0 {
		if err := checkSecret(secret); err != nil {
			logger.Error("refusing to start with a weak JOIN_SECRET", "err", err)
			os.Exit(1)
		}
	}
	tOpts.Secret = secret
	if prev := strings.TrimSpace(os.Getenv("JOIN_SECRET_PREVIOUS")); prev != "" {
		if err := checkSecret([]byte(prev)); err != nil {
			logger.Error("refusing a weak JOIN_SECRET_PREVIOUS", "err", err)
			os.Exit(1)
		}
		tOpts.PreviousSecret = []byte(prev)
		logger.Info("secret rotation: tokens signed with JOIN_SECRET_PREVIOUS are still accepted")
	}
	if tOpts.TrustedProxies, err = transport.ParseCIDRs(*trustedProxies); err != nil {
		logger.Error("bad -trusted-proxy-cidrs", "err", err)
		os.Exit(1)
	}
	for _, o := range strings.Split(*allowedOrigins, ",") {
		if o = strings.TrimSpace(o); o != "" {
			tOpts.AllowedOrigins = append(tOpts.AllowedOrigins, o)
		}
	}
	tOpts.CORSOrigins, err = transport.ParseCORSOrigins([]string{*corsOrigins})
	if err != nil {
		logger.Error("bad -cors-origins/CORS_ORIGINS", "err", err)
		os.Exit(1)
	}
	api := transport.New(arena, logger, profileStore, tOpts)
	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	go func() {
		logger.Info("server started",
			"addr", *addr,
			"max_players", cfg.MaxPlayers,
			"bots", cfg.Bots,
			"arena_radius", cfg.ArenaRadius,
			"tick_rate", cfg.TickRate,
			"snapshot_rate", cfg.SnapshotRate,
		)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("http server failed", "err", err)
			cancel()
		}
	}()

	<-ctx.Done()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	closeCtx, closeCancel := context.WithTimeout(shutdownCtx, 2*time.Second)
	api.CloseSessions(closeCtx)
	closeCancel()
	_ = httpServer.Shutdown(shutdownCtx)
	if err := profileStore.Flush(); err != nil {
		logger.Error("final profile flush failed", "err", err)
	}
	logger.Info("server stopped")
	if crashed.Load() {
		os.Exit(1)
	}
}

// checkSecret rejects secrets that would let anyone forge join/profile tokens.
func checkSecret(secret []byte) error {
	if len(secret) < 32 {
		return fmt.Errorf("secret is %d bytes, need at least 32 (openssl rand -hex 32)", len(secret))
	}
	lower := strings.ToLower(string(secret))
	for _, weak := range []string{"change-me", "changeme", "dev-secret", "replace-with", "secret-here", "example"} {
		if strings.Contains(lower, weak) {
			return fmt.Errorf("secret looks like a placeholder (%q)", weak)
		}
	}
	return nil
}

func loadOrCreateSecret(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		secret := strings.TrimSpace(string(data))
		if secret != "" {
			return []byte(secret), nil
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	secret := base64.RawURLEncoding.EncodeToString(raw[:])
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
		return nil, err
	}
	return []byte(secret), nil
}
