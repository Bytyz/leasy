package transport

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// ipLimiter enforces per-client-IP limits: a token bucket for /api/join and a
// cap on concurrent WebSocket connections. Without it one script could take
// every arena slot or flood the join endpoint.
type ipLimiter struct {
	mu          sync.Mutex
	clients     map[netip.Addr]*ipState
	joinRate    float64 // tokens per second
	joinBurst   float64
	maxConns    int
	lastCleanup time.Time
}

type ipState struct {
	tokens float64
	last   time.Time
	conns  int
}

func newIPLimiter(joinsPerMinute, maxConns int) *ipLimiter {
	burst := float64(joinsPerMinute) / 3
	if burst < 5 {
		burst = 5
	}
	return &ipLimiter{
		clients:   make(map[netip.Addr]*ipState),
		joinRate:  float64(joinsPerMinute) / 60,
		joinBurst: burst,
		maxConns:  maxConns,
	}
}

func (l *ipLimiter) state(ip netip.Addr, now time.Time) *ipState {
	if now.Sub(l.lastCleanup) > time.Minute {
		for k, st := range l.clients {
			if st.conns == 0 && now.Sub(st.last) > 10*time.Minute {
				delete(l.clients, k)
			}
		}
		l.lastCleanup = now
	}
	st := l.clients[ip]
	if st == nil {
		st = &ipState{tokens: l.joinBurst, last: now}
		l.clients[ip] = st
	}
	return st
}

func (l *ipLimiter) allowJoin(ip netip.Addr) bool {
	if l == nil || l.joinRate <= 0 {
		return true
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	st := l.state(ip, now)
	st.tokens += now.Sub(st.last).Seconds() * l.joinRate
	if st.tokens > l.joinBurst {
		st.tokens = l.joinBurst
	}
	st.last = now
	if st.tokens < 1 {
		return false
	}
	st.tokens--
	return true
}

// acquireConn reserves a connection slot; call the returned func on close.
func (l *ipLimiter) acquireConn(ip netip.Addr) (release func(), ok bool) {
	if l == nil || l.maxConns <= 0 {
		return func() {}, true
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	st := l.state(ip, now)
	if st.conns >= l.maxConns {
		return nil, false
	}
	st.conns++
	st.last = now
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			st.conns--
			st.last = time.Now()
			l.mu.Unlock()
		})
	}, true
}

// ParseCIDRs parses a comma-separated list of prefixes or bare addresses.
func ParseCIDRs(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(list, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			addr, err := netip.ParseAddr(part)
			if err != nil {
				return nil, err
			}
			out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, err
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// clientIP returns the real client address. X-Real-IP is honoured only when
// the direct peer is a trusted proxy (Caddy), which in turn derives it from
// CF-Connecting-IP only for Cloudflare's ranges.
func (s *Server) clientIP(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	peer = peer.Unmap()
	if hdr := r.Header.Get("X-Real-IP"); hdr != "" && s.trusted(peer) {
		if real, err := netip.ParseAddr(strings.TrimSpace(hdr)); err == nil {
			return limitKey(real.Unmap())
		}
	}
	return limitKey(peer)
}

// limitKey is the address per-IP limits are keyed on. An IPv6 client
// controls a whole /64 (2^64 addresses), so limits apply to the /64 (S1).
func limitKey(ip netip.Addr) netip.Addr {
	if ip.Is6() && !ip.Is4In6() {
		return netip.PrefixFrom(ip, 64).Masked().Addr()
	}
	return ip
}

func (s *Server) trusted(peer netip.Addr) bool {
	for _, p := range s.opts.TrustedProxies {
		if p.Contains(peer) {
			return true
		}
	}
	return false
}
