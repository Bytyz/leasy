package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/coder/websocket"

	"leasy/server/internal/game"
	"leasy/server/internal/profiles"
	"leasy/server/internal/protocol"
)

// Options configure the HTTP/WebSocket front of the game server.
type Options struct {
	Secret         []byte
	PreviousSecret []byte // accepted for verification during a key rotation
	// AllowedOrigins are extra host patterns (coder/websocket syntax) allowed
	// to open the socket. Same-origin requests are always allowed; empty
	// means same-origin only.
	AllowedOrigins []string
	// CORSOrigins are exact browser origins allowed to call /api/* across
	// origins (for example https://leasy.fun). Empty = same-origin only.
	CORSOrigins []string
	// TrustedProxies may set X-Real-IP (normally only loopback = Caddy).
	TrustedProxies []netip.Prefix
	MaxConnsPerIP  int // 0 = unlimited
	JoinsPerMinute int // per IP; 0 = unlimited
}

// DefaultOptions are safe production defaults.
func DefaultOptions() Options {
	loopback, _ := ParseCIDRs("127.0.0.0/8,::1/128")
	return Options{
		TrustedProxies: loopback,
		MaxConnsPerIP:  8, // NAT/CGNAT households; still far below 1000 slots
		JoinsPerMinute: 30,
	}
}

type Server struct {
	arena       *game.Arena
	logger      *slog.Logger
	secret      []byte
	prevSecret  []byte
	profiles    *profiles.Store
	opts        Options
	corsOrigins map[string]struct{}
	limiter     *ipLimiter
	nonces      nonceStore
	nextID      atomic.Uint32

	rejectedJoins atomic.Uint64
	rejectedConns atomic.Uint64
	rateKicks     atomic.Uint64
	badHello      atomic.Uint64

	sessionsMu sync.Mutex
	sessions   map[*Session]struct{}
	draining   bool           // guarded by sessionsMu; no new sessions
	writers    sync.WaitGroup // running writeLoops
}

func New(arena *game.Arena, logger *slog.Logger, profileStore *profiles.Store, opts Options) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	secret := opts.Secret
	if len(secret) == 0 {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			panic(err)
		}
	}
	corsOrigins := make(map[string]struct{}, len(opts.CORSOrigins))
	for _, origin := range opts.CORSOrigins {
		if origin = strings.ToLower(strings.TrimSpace(origin)); origin != "" {
			corsOrigins[origin] = struct{}{}
		}
	}
	s := &Server{
		arena:       arena,
		logger:      logger,
		secret:      secret,
		prevSecret:  opts.PreviousSecret,
		profiles:    profileStore,
		opts:        opts,
		corsOrigins: corsOrigins,
		limiter:     newIPLimiter(opts.JoinsPerMinute, opts.MaxConnsPerIP),
		sessions:    make(map[*Session]struct{}),
	}
	var seed [4]byte
	if _, err := rand.Read(seed[:]); err != nil {
		panic(err)
	}
	s.nextID.Store(binary.LittleEndian.Uint32(seed[:]) | 1)
	return s
}

// CloseSessions tells every connected client that the server restarts (close
// code 1012) and refuses new joins and sockets from then on. It returns when
// all sockets are closed or ctx is done. http.Server.Shutdown does not do
// this: it ignores hijacked connections, so clients would only see the
// connection break.
func (s *Server) CloseSessions(ctx context.Context) {
	s.sessionsMu.Lock()
	s.draining = true
	for session := range s.sessions {
		session.CloseForRestart()
	}
	s.sessionsMu.Unlock()
	done := make(chan struct{})
	go func() {
		s.writers.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (s *Server) isDraining() bool {
	s.sessionsMu.Lock()
	defer s.sessionsMu.Unlock()
	return s.draining
}

// startSession registers a session and starts its writer; false when the
// server is shutting down.
func (s *Server) startSession(session *Session, conn *websocket.Conn) bool {
	s.sessionsMu.Lock()
	defer s.sessionsMu.Unlock()
	if s.draining {
		return false
	}
	s.sessions[session] = struct{}{}
	s.writers.Add(1)
	go func() {
		defer s.writers.Done()
		s.writeLoop(session, conn)
	}()
	return true
}

func (s *Server) endSession(session *Session) {
	s.sessionsMu.Lock()
	delete(s.sessions, session)
	s.sessionsMu.Unlock()
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/join", s.handleJoin)
	mux.HandleFunc("POST /api/profile", s.handleProfile)
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/ping", s.handlePing)
	mux.HandleFunc("GET /api/records", s.handleRecords)
	mux.HandleFunc("GET /metrics", s.handleMetrics)
	mux.HandleFunc("GET /ws", s.handleWS)
	return s.cors(mux)
}

// ParseCORSOrigins parses a comma-separated list of exact browser origins
// (scheme://host[:port]) for the cross-origin /api allowlist. Wildcards are
// rejected on purpose: the API hands out join/profile tokens.
func ParseCORSOrigins(items []string) ([]string, error) {
	var out []string
	seen := make(map[string]struct{})
	for _, item := range items {
		for _, raw := range strings.Split(item, ",") {
			origin := strings.TrimSpace(raw)
			if origin == "" {
				continue
			}
			origin = strings.TrimRight(origin, "/")
			u, err := url.Parse(origin)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
				u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
				return nil, fmt.Errorf("invalid CORS origin %q", raw)
			}
			origin = strings.ToLower(u.Scheme + "://" + u.Host)
			if _, ok := seen[origin]; !ok {
				seen[origin] = struct{}{}
				out = append(out, origin)
			}
		}
	}
	return out, nil
}

// cors handles cross-origin API calls from explicitly allowed origins. It
// runs before the ServeMux so OPTIONS preflights for POST JSON endpoints are
// answered without hitting a method-not-allowed response.
func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Origin")
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		_, allowed := s.corsOrigins[strings.ToLower(origin)]
		if origin != "" && allowed {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			if r.Method == http.MethodOptions {
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
				w.Header().Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		} else if r.Method == http.MethodOptions {
			if origin != "" {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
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

type profileRequest struct {
	ProfileToken string `json:"profileToken"`
}

type profileResponse struct {
	BestScore uint32 `json:"bestScore"`
	Games     uint32 `json:"games"`
	Kills     uint32 `json:"kills"`
}

type joinResponse struct {
	Token           string          `json:"token"`
	PlayerID        uint32          `json:"playerId"`
	WSPath          string          `json:"wsPath"`
	ProfileToken    string          `json:"profileToken"`
	Profile         profileResponse `json:"profile"`
	ProtocolVersion int             `json:"protocolVersion"`
}

func (s *Server) handleJoin(w http.ResponseWriter, r *http.Request) {
	// application/json makes cross-site form/fetch posts preflighted, and
	// there is no CORS policy, so other sites cannot mint tokens via browsers.
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		http.Error(w, "content type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	if s.isDraining() {
		w.Header().Set("Retry-After", "2")
		http.Error(w, restartText, http.StatusServiceUnavailable)
		return
	}
	if !s.limiter.allowJoin(s.clientIP(r)) {
		s.rejectedJoins.Add(1)
		w.Header().Set("Retry-After", "10")
		http.Error(w, "too many joins, slow down", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	var req joinRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := sanitizeName(req.Name)
	skin := req.Skin
	if skin < 0 {
		skin = 0
	}
	skin %= game.SkinCount
	profileID, profile, profileToken := s.resolveProfile(name, uint8(skin), req.ProfileToken)
	id := s.allocPlayerID()
	token := s.issueToken(id, profileID, name, uint8(skin))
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
		ProtocolVersion: protocol.ProtocolVersion,
	})
}

// handleProfile returns the current profile stats for a signed profile token.
// Used by the menu to refresh Kills/Best/Games without minting a new join.
func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		http.Error(w, "content type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	var req profileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	profileID, err := s.verifyProfileToken(req.ProfileToken)
	if err != nil {
		http.Error(w, "invalid profile token", http.StatusUnauthorized)
		return
	}
	p := profiles.Profile{}
	if s.profiles != nil {
		if got, ok := s.profiles.Get(profileID); ok {
			p = got
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"profile": profileResponse{
			BestScore: p.BestScore,
			Games:     p.Games,
			Kills:     p.Kills,
		},
	})
}

// resolveProfile maps a profile token to a profile ID. Nothing is stored
// here: a new visitor only gets a signed fresh ID, and the profile record is
// created when their first game ends.
func (s *Server) resolveProfile(name string, skin uint8, token string) (uint32, profiles.Profile, string) {
	if s.profiles == nil {
		return 0, profiles.Profile{}, ""
	}
	if token != "" {
		if profileID, err := s.verifyProfileToken(token); err == nil {
			p, ok := s.profiles.Identify(profileID, name, skin)
			if !ok {
				p = profiles.Profile{ID: profileID}
			}
			return profileID, p, s.issueProfileToken(profileID)
		}
	}
	id := s.profiles.NewID()
	return id, profiles.Profile{ID: id}, s.issueProfileToken(id)
}

func (s *Server) handleRecords(w http.ResponseWriter, r *http.Request) {
	type record struct {
		Name  string `json:"name"`
		Score uint32 `json:"score"`
		Kills uint32 `json:"kills"`
	}
	records := make([]record, 0, 10)
	if s.profiles != nil {
		for _, p := range s.profiles.TopScores(10) {
			records = append(records, record{Name: p.Name, Score: p.DailyBestScore, Kills: p.Kills})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	// Same data for everybody: let Cloudflare/browsers absorb repeat requests.
	// A cross-origin answer carries a per-origin Access-Control-Allow-Origin,
	// and Cloudflare ignores Vary: Origin, so only the browser may cache it.
	if r.Header.Get("Origin") != "" {
		w.Header().Set("Cache-Control", "private, max-age=10")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=10")
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"records": records})
}

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	st := s.arena.Stats()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	var b strings.Builder
	metric := func(name, typ, help string, v any) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n%s %v\n", name, help, name, typ, name, v)
	}
	metric("leasy_players", "gauge", "Players in the arena (incl. disconnect grace).", st.Players)
	metric("leasy_players_connected", "gauge", "Players with an open socket.", st.Connected)
	metric("leasy_snakes", "gauge", "Alive snakes including bots.", st.Snakes)
	metric("leasy_food", "gauge", "Alive food pellets.", st.Food)
	metric("leasy_tick", "counter", "Current simulation tick.", st.Tick)
	metric("leasy_tick_ms", "gauge", "Last tick duration in milliseconds.", fmt.Sprintf("%.3f", st.TickMS))
	metric("leasy_tick_avg_ms", "gauge", "Average tick duration over the last 8 s.", fmt.Sprintf("%.3f", st.TickAvgMS))
	metric("leasy_tick_p95_ms", "gauge", "p95 tick duration over the last 8 s.", fmt.Sprintf("%.3f", st.TickP95MS))
	metric("leasy_tick_p99_ms", "gauge", "p99 tick duration over the last 8 s.", fmt.Sprintf("%.3f", st.TickP99MS))
	metric("leasy_tick_over_budget_total", "counter", "Ticks that exceeded the tick period.", st.TickOverBudget)
	fmt.Fprintf(&b, "# HELP leasy_phase_ms Average milliseconds per tick phase over the last second.\n# TYPE leasy_phase_ms gauge\n")
	for _, ph := range []struct {
		name string
		v    float64
	}{
		{"events", st.Phases.Events}, {"bots", st.Phases.Bots}, {"move", st.Phases.Move},
		{"index", st.Phases.Index}, {"food", st.Phases.Food}, {"collide", st.Phases.Collide},
		{"snapshots", st.Phases.Snapshots},
	} {
		fmt.Fprintf(&b, "leasy_phase_ms{phase=%q} %.3f\n", ph.name, ph.v)
	}
	metric("leasy_uptime_seconds", "gauge", "Arena uptime.", st.UptimeSeconds)
	metric("leasy_joins_total", "counter", "Successful joins.", st.Joins)
	metric("leasy_resumes_total", "counter", "Snakes resumed after a reconnect.", st.Resumes)
	metric("leasy_deaths_total", "counter", "Snake deaths.", st.Deaths)
	metric("leasy_snapshots_sent_total", "counter", "Snapshots delivered.", st.SnapshotsSent)
	metric("leasy_snapshot_bytes_total", "counter", "Snapshot bytes delivered.", st.SnapshotBytes)
	metric("leasy_snapshots_dropped_total", "counter", "Snapshots dropped by backpressure.", st.SnapshotsDropped)
	metric("leasy_food_resyncs_total", "counter", "Viewer food resyncs after dropped snapshots.", st.FoodResyncs)
	metric("leasy_eat_requests_total", "counter", "Client food pickup requests.", st.EatRequests)
	metric("leasy_eat_accepted_total", "counter", "Client food pickup requests accepted.", st.EatAccepted)
	metric("leasy_eat_rejected_total", "counter", "Client food pickup requests rejected (rate or distance).", st.EatRejected)
	metric("leasy_events_dropped_total", "counter", "Arena events dropped because the queue was full.", st.EventsDropped)
	metric("leasy_idle_kicks_total", "counter", "Players disconnected for idling dead in the menu.", st.IdleKicks)
	metric("leasy_join_rejected_total", "counter", "Joins rejected by the per-IP rate limit.", s.rejectedJoins.Load())
	metric("leasy_conn_rejected_total", "counter", "Sockets rejected by the per-IP connection cap.", s.rejectedConns.Load())
	metric("leasy_rate_kicks_total", "counter", "Sockets closed for exceeding the message rate.", s.rateKicks.Load())
	metric("leasy_bad_hello_total", "counter", "Sockets closed for a missing/invalid hello.", s.badHello.Load())
	metric("go_goroutines", "gauge", "Number of goroutines.", runtime.NumGoroutine())
	metric("go_memstats_alloc_bytes", "gauge", "Allocated heap bytes.", mem.Alloc)
	metric("go_memstats_sys_bytes", "gauge", "Total memory obtained from the OS.", mem.Sys)
	metric("go_gc_cycles_total", "counter", "Completed GC cycles.", mem.NumGC)
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) handlePing(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = fmt.Fprintf(w, `{"ok":true,"protocolVersion":%d}`, protocol.ProtocolVersion)
}

// handleHealth answers liveness checks. Arena telemetry (tick timings, eat
// counters...) is only included for local callers: a direct loopback peer
// that did not come through the proxy (no X-Real-IP). Public callers get
// {"ok":true} without it (S6).
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	body := map[string]any{
		"ok":   true,
		"time": time.Now().UTC().Format(time.RFC3339),
	}
	if localRequest(r) {
		body["stats"] = s.arena.Stats()
	}
	_ = json.NewEncoder(w).Encode(body)
}

func localRequest(r *http.Request) bool {
	if r.Header.Get("X-Real-IP") != "" || r.Header.Get("X-Forwarded-For") != "" {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

const (
	helloTimeout = 5 * time.Second
	readTimeout  = 30 * time.Second // clients ping every second
	writeTimeout = 5 * time.Second
	outdatedText = "Page will be reloaded to play again"
	restartText  = "Server is restarting"
)

// readHello authenticates a new socket. The join token travels in the first
// frame instead of the URL, so it never lands in proxy or CDN access logs.
func (s *Server) readHello(ctx context.Context, conn *websocket.Conn) (tokenPayload, error) {
	ctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()
	typ, data, err := conn.Read(ctx)
	if err != nil {
		return tokenPayload{}, err
	}
	if typ != websocket.MessageBinary || len(data) < 4 || data[0] != protocol.MsgHello {
		return tokenPayload{}, errOutdated
	}
	r := &protocol.Reader{B: data, Off: 1}
	if r.U8() != protocol.ProtocolVersion {
		return tokenPayload{}, errOutdated
	}
	payload, err := s.verifyToken(r.Str16())
	if err != nil {
		return tokenPayload{}, errBadToken
	}
	if !s.nonces.consume(payload.Nonce, payload.Expires) {
		return tokenPayload{}, errBadToken // replayed token
	}
	return payload, nil
}

var (
	errOutdated = errors.New("outdated client")
	errBadToken = errors.New("invalid or reused token")
)

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	release, ok := s.limiter.acquireConn(ip)
	if !ok {
		s.rejectedConns.Add(1)
		http.Error(w, "too many connections from this address", http.StatusTooManyRequests)
		return
	}
	defer release()

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// nil/empty patterns = same-origin only (Origin host must match Host);
		// non-browser clients without an Origin header are allowed and still
		// need a valid single-use join token.
		OriginPatterns: s.opts.AllowedOrigins,
	})
	if err != nil {
		s.logger.Debug("websocket accept failed", "err", err)
		return
	}
	conn.SetReadLimit(1024)

	payload, err := s.readHello(r.Context(), conn)
	if err != nil {
		s.badHello.Add(1)
		switch {
		case errors.Is(err, errOutdated):
			conn.Close(websocket.StatusPolicyViolation, outdatedText)
		case errors.Is(err, errBadToken):
			conn.Close(websocket.StatusPolicyViolation, "Session expired, please try again")
		default:
			conn.CloseNow()
		}
		return
	}
	name := sanitizeName(payload.Name)
	skin := payload.Skin % game.SkinCount
	var best uint32
	if s.profiles != nil && payload.ProfileID != 0 {
		if p, ok := s.profiles.Get(payload.ProfileID); ok {
			best = p.BestScore
		}
	}

	var session *Session
	session = newSession(payload.PlayerID, name, skin, func() {
		s.arena.PostLeave(payload.PlayerID, session)
	})
	defer session.Close()

	// Queue Join before the writer starts so a fast write failure cannot put
	// the leave ahead of the join.
	joined := s.arena.Post(game.Event{
		Type:      game.EventJoin,
		ID:        payload.PlayerID,
		ProfileID: payload.ProfileID,
		BestScore: best,
		Name:      name,
		Skin:      skin,
		Conn:      session,
		Input:     &session.Input,
	})
	if !joined {
		conn.Close(websocket.StatusTryAgainLater, "arena is busy")
		return
	}

	if !s.startSession(session, conn) {
		conn.Close(websocket.StatusServiceRestart, restartText)
		return
	}
	defer s.endSession(session)

	// One idle timer and one read buffer per connection instead of a context
	// with a timer and a fresh io.ReadAll buffer per message (R7): at 1000
	// players sending input 30 times a second that was megabytes of garbage
	// per second. The timer closes the socket after readTimeout of silence,
	// which makes the blocked read return, as the per-read deadline did.
	idle := time.AfterFunc(readTimeout, func() { conn.CloseNow() })
	defer idle.Stop()
	var buf bytes.Buffer
	ctx := r.Context()
	for {
		typ, rd, err := conn.Reader(ctx)
		if err != nil {
			break
		}
		buf.Reset()
		if _, err := buf.ReadFrom(rd); err != nil {
			break
		}
		idle.Reset(readTimeout)
		data := buf.Bytes()
		if typ != websocket.MessageBinary || len(data) == 0 {
			break
		}
		if !session.AllowMessage(time.Now()) {
			s.rateKicks.Add(1)
			s.logger.Warn("session message rate exceeded", "player", payload.PlayerID)
			break
		}
		switch data[0] {
		case protocol.MsgInput:
			// [type][tick u32][angle u16][flags u8]: tick is the server
			// tick the client's prediction applied this input at.
			if len(data) < 8 {
				continue
			}
			tick := binary.LittleEndian.Uint32(data[1:5])
			angle := binary.LittleEndian.Uint16(data[5:7])
			session.Input.Store(tick, angle, data[7]&1 != 0)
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
			s.arena.Post(game.Event{Type: game.EventRespawn, ID: payload.PlayerID, Skin: skinByte})
		case protocol.MsgEat:
			if len(data) < 5 {
				continue
			}
			s.arena.Post(game.Event{
				Type:   game.EventEat,
				ID:     payload.PlayerID,
				FoodID: binary.LittleEndian.Uint32(data[1:5]),
			})
		case protocol.MsgStop:
			s.arena.Post(game.Event{Type: game.EventStop, ID: payload.PlayerID})
		case protocol.MsgEmote:
			if len(data) < 2 || data[1] > 9 {
				continue
			}
			s.arena.Post(game.Event{Type: game.EventEmote, ID: payload.PlayerID, Emote: data[1]})
		}
	}
}

func (s *Server) writeLoop(session *Session, conn *websocket.Conn) {
	// A stuck write (client not reading) closes the socket after
	// writeTimeout; one reusable timer instead of a context per message.
	stuck := time.AfterFunc(time.Hour, func() { conn.CloseNow() })
	stuck.Stop()
	defer stuck.Stop()
	write := func(msg []byte) bool {
		stuck.Reset(writeTimeout)
		err := conn.Write(context.Background(), websocket.MessageBinary, msg)
		stuck.Stop()
		if protocol.IsPooled(msg) {
			protocol.PutBuffer(msg)
		}
		return err == nil
	}

	for {
		select {
		case <-session.Done:
			// Flush a few queued messages (for example a fatal error) before
			// closing the socket.
			code, reason := websocket.StatusNormalClosure, ""
			if session.restart.Load() {
				code, reason = websocket.StatusServiceRestart, restartText
			}
			for i := 0; i < 8; i++ {
				select {
				case msg := <-session.Send:
					if !write(msg) {
						conn.CloseNow()
						return
					}
				default:
					conn.Close(code, reason)
					return
				}
			}
			conn.Close(code, reason)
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

// maxCombiningPerRune limits stacked combining marks ("Zalgo" text).
const maxCombiningPerRune = 2

func sanitizeName(raw string) string {
	raw = strings.TrimSpace(raw)
	var b strings.Builder
	n := 0
	lastSpace := false
	combining := 0
	for _, r := range raw {
		// Cf covers zero-width characters and every bidi control
		// (U+200B..200F, U+202A..202E, U+2066..2069, U+061C, U+FEFF).
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == unicode.ReplacementChar {
			continue
		}
		if unicode.In(r, unicode.Mn, unicode.Me) {
			if n == 0 || combining >= maxCombiningPerRune {
				continue
			}
			combining++
			b.WriteRune(r)
			continue
		}
		combining = 0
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
		return "leasy.fun"
	}
	return name
}
