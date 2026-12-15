package transport

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/coder/websocket"

	"leasy/server/internal/game"
	"leasy/server/internal/profiles"
	"leasy/server/internal/protocol"
)

type Server struct {
	arena    *game.Arena
	logger   *slog.Logger
	secret   []byte
	profiles *profiles.Store
	nextID   atomic.Uint32
}

func New(arena *game.Arena, logger *slog.Logger, secret []byte, profileStore *profiles.Store) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	if len(secret) == 0 {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			panic(err)
		}
	}
	s := &Server{arena: arena, logger: logger, secret: secret, profiles: profileStore}
	var seed [4]byte
	if _, err := rand.Read(seed[:]); err != nil {
		panic(err)
	}
	s.nextID.Store(binary.LittleEndian.Uint32(seed[:]) | 1)
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/join", s.handleJoin)
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/records", s.handleRecords)
	mux.HandleFunc("GET /metrics", s.handleMetrics)
	mux.HandleFunc("GET /ws", s.handleWS)
	return mux
}

func (s *Server) allocPlayerID() uint32 {
	for {
		id := s.nextID.Add(1) & 0x3fffffff // humans live below the bot range
		if id != 0 {
			return id
		}
	}
}

type joinRequest struct {
	Name         string `json:"name"`
	Skin         int    `json:"skin"`
	ProfileToken string `json:"profileToken"`
}

type profileResponse struct {
	BestScore uint32 `json:"bestScore"`
	Games     uint32 `json:"games"`
	Kills     uint32 `json:"kills"`
}

type joinResponse struct {
	Token        string          `json:"token"`
	PlayerID     uint32          `json:"playerId"`
	WSPath       string          `json:"wsPath"`
	ProfileToken string          `json:"profileToken"`
	Profile      profileResponse `json:"profile"`
}

func (s *Server) handleJoin(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	var req joinRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := sanitizeName(req.Name)
	skin := req.Skin
	if skin < 0 {
		skin = 0
	}
	if skin >= game.SkinCount {
		skin = skin % game.SkinCount
	}
	profile, profileToken := s.resolveProfile(name, uint8(skin), req.ProfileToken)
	id := s.allocPlayerID()
	token := s.issueToken(id, profile.ID, profile.Name, profile.Skin)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(joinResponse{
		Token:        token,
		PlayerID:     id,
		WSPath:       "/ws",
		ProfileToken: profileToken,
		Profile: profileResponse{
			BestScore: profile.BestScore,
			Games:     profile.Games,
			Kills:     profile.Kills,
		},
	})
}

func (s *Server) resolveProfile(name string, skin uint8, token string) (profiles.Profile, string) {
	if s.profiles == nil {
		return profiles.Profile{}, ""
	}
	if token != "" {
		if profileID, err := s.verifyProfileToken(token); err == nil {
			if p, ok := s.profiles.Identify(profileID, name, skin); ok {
				return p, s.issueProfileToken(profileID)
			}
			p := s.profiles.Upsert(profileID, name, skin)
			return p, s.issueProfileToken(profileID)
		}
	}
	p := s.profiles.Create(name, skin)
	return p, s.issueProfileToken(p.ID)
}

func (s *Server) handleRecords(w http.ResponseWriter, _ *http.Request) {
	type record struct {
		Name  string `json:"name"`
		Score uint32 `json:"score"`
		Kills uint32 `json:"kills"`
	}
	records := make([]record, 0, 10)
	if s.profiles != nil {
		for _, p := range s.profiles.TopScores(10) {
			records = append(records, record{Name: p.Name, Score: p.BestScore, Kills: p.Kills})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"records": records})
}

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	st := s.arena.Stats()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, `# HELP leasy_players Connected players.
# TYPE leasy_players gauge
leasy_players %d
# HELP leasy_snakes Alive snakes including bots.
# TYPE leasy_snakes gauge
leasy_snakes %d
# HELP leasy_food Alive food pellets.
# TYPE leasy_food gauge
leasy_food %d
# HELP leasy_tick Current simulation tick.
# TYPE leasy_tick counter
leasy_tick %d
# HELP leasy_tick_ms Last tick duration in milliseconds.
# TYPE leasy_tick_ms gauge
leasy_tick_ms %.3f
leasy_tick_avg_ms %.3f
leasy_tick_p95_ms %.3f
leasy_tick_p99_ms %.3f
# HELP leasy_uptime_seconds Arena uptime.
# TYPE leasy_uptime_seconds gauge
leasy_uptime_seconds %d
# HELP leasy_joins_total Successful joins.
# TYPE leasy_joins_total counter
leasy_joins_total %d
# HELP leasy_deaths_total Snake deaths.
# TYPE leasy_deaths_total counter
leasy_deaths_total %d
# HELP leasy_snapshots_sent_total Snapshots delivered.
# TYPE leasy_snapshots_sent_total counter
leasy_snapshots_sent_total %d
# HELP leasy_snapshot_bytes_total Snapshot bytes delivered.
# TYPE leasy_snapshot_bytes_total counter
leasy_snapshot_bytes_total %d
# HELP leasy_snapshots_dropped_total Snapshots dropped by backpressure.
# TYPE leasy_snapshots_dropped_total counter
leasy_snapshots_dropped_total %d
# HELP leasy_eat_requests_total Client food pickup requests.
# TYPE leasy_eat_requests_total counter
leasy_eat_requests_total %d
# HELP leasy_eat_accepted_total Client food pickup requests accepted by the server.
# TYPE leasy_eat_accepted_total counter
leasy_eat_accepted_total %d
# HELP go_goroutines Number of goroutines.
# TYPE go_goroutines gauge
go_goroutines %d
# HELP go_memstats_alloc_bytes Allocated heap bytes.
# TYPE go_memstats_alloc_bytes gauge
go_memstats_alloc_bytes %d
# HELP go_memstats_sys_bytes Total memory obtained from the OS.
# TYPE go_memstats_sys_bytes gauge
go_memstats_sys_bytes %d
`,
		st.Players, st.Snakes, st.Food, st.Tick, st.TickMS,
		st.TickAvgMS, st.TickP95MS, st.TickP99MS,
		st.UptimeSeconds, st.Joins, st.Deaths, st.SnapshotsSent,
		st.SnapshotBytes, st.SnapshotsDropped, st.EatRequests, st.EatAccepted,
		runtime.NumGoroutine(), mem.Alloc, mem.Sys,
	)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":    true,
		"time":  time.Now().UTC().Format(time.RFC3339),
		"stats": s.arena.Stats(),
	})
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	payload, err := s.verifyToken(r.URL.Query().Get("token"))
	if err != nil {
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}
	name := sanitizeName(payload.Name)
	skin := payload.Skin % game.SkinCount

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// The join token is the actual authorization. Origin checks are handled
		// by CORS/proxy rules in production.
		OriginPatterns: []string{"*"},
	})
	if err != nil {
		s.logger.Warn("websocket accept failed", "err", err)
		return
	}
	conn.SetReadLimit(1024)

	session := newSession(payload.PlayerID, name, skin, func() {
		s.arena.Post(game.Event{Type: game.EventLeave, ID: payload.PlayerID})
	})
	defer session.Close()

	// Queue Join before the writer starts so a fast write failure cannot put
	// Leave ahead of Join in the arena event queue.
	joined := s.arena.Post(game.Event{
		Type:      game.EventJoin,
		ID:        payload.PlayerID,
		ProfileID: payload.ProfileID,
		Name:      name,
		Skin:      skin,
		Conn:      session,
	})
	if !joined {
		conn.Close(websocket.StatusTryAgainLater, "arena is busy")
		return
	}

	go s.writeLoop(session, conn)

	for {
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		typ, data, err := conn.Read(ctx)
		cancel()
		if err != nil {
			break
		}
		if typ != websocket.MessageBinary || len(data) == 0 {
			break
		}
		if !session.AllowMessage(time.Now()) {
			s.logger.Warn("session message rate exceeded", "player", payload.PlayerID)
			break
		}
		switch data[0] {
		case protocol.MsgInput:
			if len(data) < 10 {
				continue
			}
			seq := binary.LittleEndian.Uint32(data[1:5])
			angle := math.Float32frombits(binary.LittleEndian.Uint32(data[5:9]))
			if math.IsNaN(float64(angle)) || math.IsInf(float64(angle), 0) {
				continue
			}
			s.arena.Post(game.Event{
				Type:  game.EventInput,
				ID:    payload.PlayerID,
				Seq:   seq,
				Angle: float64(angle),
				Boost: data[9] != 0,
			})
		case protocol.MsgPing:
			if len(data) < 9 {
				continue
			}
			clientTime := math.Float64frombits(binary.LittleEndian.Uint64(data[1:9]))
			pong := protocol.New(protocol.MsgPong)
			pong.F64(clientTime)
			session.TrySend(pong.B)
		case protocol.MsgRespawn:
			skinByte := uint8(0)
			if len(data) >= 2 {
				skinByte = data[1] % game.SkinCount
			}
			s.arena.Post(game.Event{
				Type: game.EventRespawn,
				ID:   payload.PlayerID,
				Skin: skinByte,
			})
		case protocol.MsgEat:
			if len(data) < 5 {
				continue
			}
			foodID := binary.LittleEndian.Uint32(data[1:5])
			s.arena.Post(game.Event{
				Type:   game.EventEat,
				ID:     payload.PlayerID,
				FoodID: foodID,
			})
		case protocol.MsgStop:
			s.arena.Post(game.Event{
				Type: game.EventStop,
				ID:   payload.PlayerID,
			})
		}
	}
}

func (s *Server) writeLoop(session *Session, conn *websocket.Conn) {
	write := func(msg []byte) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return conn.Write(ctx, websocket.MessageBinary, msg) == nil
	}

	for {
		select {
		case <-session.Done:
			// Flush a few queued messages (for example a fatal error) before
			// closing the socket.
			for i := 0; i < 8; i++ {
				select {
				case msg := <-session.Send:
					if !write(msg) {
						conn.CloseNow()
						return
					}
				default:
					conn.CloseNow()
					return
				}
			}
			conn.CloseNow()
			return
		case msg := <-session.Send:
			if !write(msg) {
				session.Close()
				conn.CloseNow()
				return
			}
		}
	}
}

func sanitizeName(raw string) string {
	raw = strings.TrimSpace(raw)
	var b strings.Builder
	n := 0
	lastSpace := false
	for _, r := range raw {
		if unicode.IsControl(r) || r == '\u200b' || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			continue
		}
		if unicode.IsSpace(r) {
			if lastSpace {
				continue
			}
			r = ' '
			lastSpace = true
		} else {
			lastSpace = false
		}
		b.WriteRune(r)
		n++
		if n >= 16 {
			break
		}
	}
	name := strings.TrimSpace(b.String())
	if name == "" {
		return "Snake"
	}
	return name
}
