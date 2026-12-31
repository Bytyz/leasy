package transport

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"leasy/server/internal/game"
	"leasy/server/internal/profiles"
	"leasy/server/internal/protocol"
)

func testServer(t *testing.T, opts Options) (*httptest.Server, *Server) {
	t.Helper()
	cfg := game.DefaultConfig()
	cfg.Bots = 0
	cfg.ArenaRadius = 2000
	cfg.Seed = 1
	arena := game.NewArena(cfg, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go arena.Run(ctx)
	store, _ := profiles.New("", nil)
	if opts.Secret == nil {
		opts.Secret = []byte("0123456789abcdef0123456789abcdef")
	}
	srv := New(arena, nil, store, opts)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, srv
}

func postJoin(t *testing.T, url string) (joinResponse, int) {
	t.Helper()
	resp, err := http.Post(url+"/api/join", "application/json", strings.NewReader(`{"name":"T","skin":1}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out joinResponse
	if resp.StatusCode == http.StatusOK {
		_ = json.NewDecoder(resp.Body).Decode(&out)
	}
	return out, resp.StatusCode
}

func hello(token string, version uint8) []byte {
	w := protocol.New(protocol.MsgHello)
	w.U8(version)
	w.Str16(token)
	return w.B
}

func dial(t *testing.T, url string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(url, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func readType(t *testing.T, c *websocket.Conn, want byte) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for 0x%x: %v", want, err)
		}
		if len(data) > 0 && data[0] == want {
			return data
		}
	}
}

func TestProfileEndpointReturnsUpdatedKills(t *testing.T) {
	store, err := profiles.New("", nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := game.DefaultConfig()
	cfg.Bots = 0
	cfg.ArenaRadius = 2000
	cfg.Seed = 1
	opts := DefaultOptions()
	opts.Secret = []byte("0123456789abcdef0123456789abcdef")
	srv := New(game.NewArena(cfg, nil), nil, store, opts)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	killerID := store.NewID()
	victimID := store.NewID()
	store.RecordGame(game.GameResult{
		ProfileID:       victimID,
		Name:            "Victim",
		Skin:            1,
		Score:           120,
		KillerProfileID: killerID,
		KillerName:      "Killer",
		KillerSkin:      2,
	})
	token := srv.issueProfileToken(killerID)
	body := strings.NewReader(`{"profileToken":"` + token + `"}`)
	resp, err := http.Post(ts.URL+"/api/profile", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("profile status = %d", resp.StatusCode)
	}
	var out struct {
		Profile profileResponse `json:"profile"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Profile.Kills != 1 || out.Profile.Games != 0 {
		t.Fatalf("profile response = %+v, want kills=1 games=0", out.Profile)
	}
	// Missing/invalid tokens must not leak profile data.
	resp2, err := http.Post(ts.URL+"/api/profile", "application/json", strings.NewReader(`{"profileToken":"nope"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad token status = %d, want 401", resp2.StatusCode)
	}
}

func TestHelloFlowAndSingleUseToken(t *testing.T) {
	ts, _ := testServer(t, DefaultOptions())
	join, code := postJoin(t, ts.URL)
	if code != http.StatusOK || join.ProtocolVersion != protocol.ProtocolVersion {
		t.Fatalf("join status %d, %+v", code, join)
	}
	c := dial(t, ts.URL)
	defer c.CloseNow()
	if err := c.Write(context.Background(), websocket.MessageBinary, hello(join.Token, protocol.ProtocolVersion)); err != nil {
		t.Fatal(err)
	}
	welcome := readType(t, c, protocol.MsgWelcome)
	// Welcome carries the 16-bit network ID (random, not the join ID).
	if id := binary.LittleEndian.Uint16(welcome[1:3]); id == 0 {
		t.Fatal("welcome has no network id")
	}
	if welcome[len(welcome)-1] != protocol.ProtocolVersion {
		t.Fatal("welcome does not announce the protocol version")
	}
	readType(t, c, protocol.MsgSnapshot)

	// Replaying the same token on a second socket must fail.
	c2 := dial(t, ts.URL)
	defer c2.CloseNow()
	_ = c2.Write(context.Background(), websocket.MessageBinary, hello(join.Token, protocol.ProtocolVersion))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, _, err := c2.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("replayed token not rejected: %v", err)
	}
	// ... and the first session keeps receiving snapshots.
	readType(t, c, protocol.MsgSnapshot)
}

func TestOutdatedClientGetsReloadMessage(t *testing.T) {
	ts, _ := testServer(t, DefaultOptions())
	join, _ := postJoin(t, ts.URL)
	c := dial(t, ts.URL)
	defer c.CloseNow()
	// An old client sends an input frame first.
	_ = c.Write(context.Background(), websocket.MessageBinary, []byte{protocol.MsgInput, 1, 0, 0, 0, 0, 0, 0, 0, 0})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _, err := c.Read(ctx)
	var ce websocket.CloseError
	if !asCloseError(err, &ce) || ce.Code != websocket.StatusPolicyViolation || ce.Reason != outdatedText {
		t.Fatalf("old client close = %v", err)
	}
	_ = join
}

func asCloseError(err error, ce *websocket.CloseError) bool {
	return errors.As(err, ce)
}

func TestJoinRequiresJSONAndIsRateLimited(t *testing.T) {
	opts := DefaultOptions()
	opts.JoinsPerMinute = 6 // burst 5
	ts, _ := testServer(t, opts)
	resp, err := http.Post(ts.URL+"/api/join", "text/plain", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain join status = %d", resp.StatusCode)
	}
	limited := false
	for i := 0; i < 10; i++ {
		if _, code := postJoin(t, ts.URL); code == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("join flood was not rate limited")
	}
}

func TestConnectionCapPerIP(t *testing.T) {
	opts := DefaultOptions()
	opts.MaxConnsPerIP = 2
	ts, _ := testServer(t, opts)
	var conns []*websocket.Conn
	for i := 0; i < 2; i++ {
		conns = append(conns, dial(t, ts.URL))
	}
	defer func() {
		for _, c := range conns {
			c.CloseNow()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("third connection from one IP allowed: err=%v resp=%v", err, resp)
	}
}

func TestCrossOriginSocketRejected(t *testing.T) {
	ts, _ := testServer(t, DefaultOptions())
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	h := http.Header{}
	h.Set("Origin", "https://evil.example")
	_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", &websocket.DialOptions{HTTPHeader: h})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin socket accepted: err=%v", err)
	}
}

func TestCrossOriginSocketAllowedForConfiguredOrigin(t *testing.T) {
	opts := DefaultOptions()
	opts.AllowedOrigins = []string{"https://leasy.fun"}
	ts, _ := testServer(t, opts)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	h := http.Header{}
	h.Set("Origin", "https://leasy.fun")
	conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", &websocket.DialOptions{HTTPHeader: h})
	if err != nil || resp == nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("configured-origin socket rejected: err=%v resp=%v", err, resp)
	}
	conn.CloseNow()
}

func TestPingEndpointAndCORS(t *testing.T) {
	opts := DefaultOptions()
	opts.CORSOrigins = []string{"https://leasy.fun"}
	_, srv := testServer(t, opts)
	handler := srv.Handler()

	// Same/allowed-origin GET returns the tiny ping payload and CORS headers.
	r := httptest.NewRequest("GET", "/api/ping", nil)
	r.Header.Set("Origin", "https://leasy.fun")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("ping response code=%d body=%q", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "https://leasy.fun" {
		t.Fatalf("ping ACAO = %q", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("ping Cache-Control = %q", got)
	}
	if !strings.Contains(w.Header().Get("Vary"), "Origin") {
		t.Fatalf("ping Vary = %q", w.Header().Get("Vary"))
	}

	// JSON POST preflight from an allowed origin succeeds.
	r = httptest.NewRequest("OPTIONS", "/api/join", nil)
	r.Header.Set("Origin", "https://leasy.fun")
	r.Header.Set("Access-Control-Request-Method", "POST")
	r.Header.Set("Access-Control-Request-Headers", "content-type")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("preflight code = %d, want 204", w.Code)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "https://leasy.fun" {
		t.Fatalf("preflight ACAO = %q", got)
	}
	if !strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), "Content-Type") {
		t.Fatalf("preflight allow headers = %q", w.Header().Get("Access-Control-Allow-Headers"))
	}

	// A different origin gets no CORS grant and its preflight is rejected.
	r = httptest.NewRequest("OPTIONS", "/api/join", nil)
	r.Header.Set("Origin", "https://evil.example")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("disallowed preflight code=%d ACAO=%q", w.Code, w.Header().Get("Access-Control-Allow-Origin"))
	}
	r = httptest.NewRequest("GET", "/api/ping", nil)
	r.Header.Set("Origin", "https://evil.example")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("disallowed GET code=%d ACAO=%q", w.Code, w.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestParseCORSOrigins(t *testing.T) {
	got, err := ParseCORSOrigins([]string{"https://leasy.fun/, https://WWW.leasy.fun", "http://127.0.0.1:5173", "https://leasy.fun"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"https://leasy.fun", "https://www.leasy.fun", "http://127.0.0.1:5173"}
	if len(got) != len(want) {
		t.Fatalf("origins = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("origins[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	for _, bad := range []string{"*", "https://leasy.fun/path", "ftp://leasy.fun", "not-an-origin"} {
		if _, err := ParseCORSOrigins([]string{bad}); err == nil {
			t.Fatalf("ParseCORSOrigins(%q) succeeded, want error", bad)
		}
	}
}

func TestClientIPTrustsOnlyConfiguredProxies(t *testing.T) {
	s := &Server{opts: DefaultOptions()}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Real-IP", "203.0.113.7")
	r.RemoteAddr = "127.0.0.1:5555"
	if got := s.clientIP(r); got != netip.MustParseAddr("203.0.113.7") {
		t.Fatalf("trusted proxy header ignored: %v", got)
	}
	r.RemoteAddr = "198.51.100.9:5555"
	if got := s.clientIP(r); got != netip.MustParseAddr("198.51.100.9") {
		t.Fatalf("spoofed X-Real-IP from untrusted peer honoured: %v", got)
	}
}

func TestPreviousSecretAcceptedDuringRotation(t *testing.T) {
	old := &Server{secret: []byte("old-secret-old-secret-old-secret")}
	tok := old.issueProfileToken(77)
	rotated := &Server{secret: []byte("new-secret-new-secret-new-secret"), prevSecret: old.secret}
	if id, err := rotated.verifyProfileToken(tok); err != nil || id != 77 {
		t.Fatalf("old token rejected during rotation: %v", err)
	}
	fresh := &Server{secret: rotated.secret}
	if _, err := fresh.verifyProfileToken(tok); err == nil {
		t.Fatal("old token accepted after rotation finished")
	}
}

func TestNonceSingleUse(t *testing.T) {
	var n nonceStore
	exp := time.Now().Add(time.Minute).Unix()
	if !n.consume("abc", exp) || n.consume("abc", exp) {
		t.Fatal("nonce reuse not detected")
	}
}

func TestClientIPGroupsIPv6ByPrefix64(t *testing.T) {
	s := &Server{opts: DefaultOptions()}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:5555"
	r.Header.Set("X-Real-IP", "2001:db8:1:2:aaaa:bbbb:cccc:dddd")
	a := s.clientIP(r)
	r.Header.Set("X-Real-IP", "2001:db8:1:2:1111:2222:3333:4444")
	b := s.clientIP(r)
	if a != b || a != netip.MustParseAddr("2001:db8:1:2::") {
		t.Fatalf("addresses of one /64 keyed apart: %v vs %v", a, b)
	}
	r.Header.Set("X-Real-IP", "2001:db8:1:3::1")
	if c := s.clientIP(r); c == a {
		t.Fatal("different /64 shares the limit")
	}
	r.Header.Set("X-Real-IP", "::ffff:203.0.113.7")
	if got := s.clientIP(r); got != netip.MustParseAddr("203.0.113.7") {
		t.Fatalf("IPv4-mapped address = %v", got)
	}
}

func TestHealthHidesStatsFromProxiedRequests(t *testing.T) {
	_, srv := testServer(t, DefaultOptions())
	get := func(remote, realIP string) map[string]any {
		r := httptest.NewRequest("GET", "/api/health", nil)
		r.RemoteAddr = remote
		if realIP != "" {
			r.Header.Set("X-Real-IP", realIP)
		}
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["ok"] != true {
			t.Fatalf("health body %q", w.Body.String())
		}
		return body
	}
	if _, ok := get("127.0.0.1:4000", "")["stats"]; !ok {
		t.Fatal("local health check lost the stats")
	}
	if _, ok := get("127.0.0.1:4000", "198.51.100.1")["stats"]; ok {
		t.Fatal("stats exposed through the proxy")
	}
	if _, ok := get("198.51.100.2:4000", "")["stats"]; ok {
		t.Fatal("stats exposed to a remote peer")
	}
}

// S19: a cross-origin records answer carries a per-origin ACAO; Cloudflare
// ignores Vary: Origin, so it must not be cached publicly.
func TestRecordsCacheControlByOrigin(t *testing.T) {
	opts := DefaultOptions()
	opts.CORSOrigins = []string{"https://leasy.fun"}
	_, srv := testServer(t, opts)
	handler := srv.Handler()
	for _, tc := range []struct{ origin, want string }{
		{"", "public, max-age=10"},
		{"https://leasy.fun", "private, max-age=10"},
	} {
		r := httptest.NewRequest("GET", "/api/records", nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != tc.want {
			t.Fatalf("origin %q: code=%d Cache-Control=%q, want %q", tc.origin, w.Code, w.Header().Get("Cache-Control"), tc.want)
		}
	}
}

// On shutdown every client is told that the server restarts, and nobody can
// join the arena that is about to go away.
func TestCloseSessionsTellsClientsToReconnect(t *testing.T) {
	ts, srv := testServer(t, DefaultOptions())
	join, _ := postJoin(t, ts.URL)
	c := dial(t, ts.URL)
	defer c.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageBinary, hello(join.Token, protocol.ProtocolVersion)); err != nil {
		t.Fatal(err)
	}
	readType(t, c, protocol.MsgWelcome)

	closed := make(chan struct{})
	go func() {
		srv.CloseSessions(ctx)
		close(closed)
	}()
	var err error
	for err == nil {
		_, _, err = c.Read(ctx)
	}
	if code := websocket.CloseStatus(err); code != websocket.StatusServiceRestart {
		t.Fatalf("close status = %v (%v), want %v", code, err, websocket.StatusServiceRestart)
	}
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("CloseSessions did not finish after the client closed")
	}
	if _, status := postJoin(t, ts.URL); status != http.StatusServiceUnavailable {
		t.Fatalf("join while shutting down = %d, want 503", status)
	}
}
