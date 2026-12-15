package transport

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

const (
	joinTokenTTL    = 2 * time.Minute
	profileTokenTTL = 180 * 24 * time.Hour // sliding: reissued on every join
	maxTokenLen     = 1024
)

type tokenPayload struct {
	Type      string `json:"t"`
	PlayerID  uint32 `json:"p"`
	ProfileID uint32 `json:"f,omitempty"`
	Name      string `json:"n"`
	Skin      uint8  `json:"s"`
	Expires   int64  `json:"e"`
	// Nonce makes join tokens single-use (see nonceStore).
	Nonce string `json:"j"`
}

type profileTokenPayload struct {
	Type      string `json:"t"`
	ProfileID uint32 `json:"p"`
	Expires   int64  `json:"e"`
}

func sign(secret []byte, payload string) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payload))
	return mac.Sum(nil)[:16]
}

func (s *Server) signPayload(v any) string {
	raw, _ := json.Marshal(v)
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return payload + "." + base64.RawURLEncoding.EncodeToString(sign(s.secret, payload))
}

// verifyPayload checks the signature against the current secret and, during a
// rotation, the previous one.
func (s *Server) verifyPayload(token string, v any) error {
	if len(token) > maxTokenLen {
		return errors.New("token too long")
	}
	payload, sigText, ok := strings.Cut(token, ".")
	if !ok || strings.Contains(sigText, ".") {
		return errors.New("malformed token")
	}
	got, err := base64.RawURLEncoding.DecodeString(sigText)
	if err != nil {
		return errors.New("bad signature")
	}
	valid := hmac.Equal(got, sign(s.secret, payload))
	if !valid && len(s.prevSecret) > 0 {
		valid = hmac.Equal(got, sign(s.prevSecret, payload))
	}
	if !valid {
		return errors.New("bad signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return errors.New("bad payload")
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return errors.New("bad payload")
	}
	return nil
}

func newNonce() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (s *Server) issueToken(id, profileID uint32, name string, skin uint8) string {
	return s.signPayload(tokenPayload{
		Type:      "join",
		PlayerID:  id,
		ProfileID: profileID,
		Name:      name,
		Skin:      skin,
		Expires:   time.Now().Add(joinTokenTTL).Unix(),
		Nonce:     newNonce(),
	})
}

func (s *Server) verifyToken(token string) (tokenPayload, error) {
	var out tokenPayload
	if err := s.verifyPayload(token, &out); err != nil {
		return out, err
	}
	if out.Type != "join" || out.PlayerID == 0 || out.Nonce == "" || time.Now().Unix() > out.Expires {
		return out, errors.New("token expired or invalid")
	}
	return out, nil
}

func (s *Server) issueProfileToken(profileID uint32) string {
	return s.signPayload(profileTokenPayload{
		Type:      "profile",
		ProfileID: profileID,
		Expires:   time.Now().Add(profileTokenTTL).Unix(),
	})
}

func (s *Server) verifyProfileToken(token string) (uint32, error) {
	var out profileTokenPayload
	if err := s.verifyPayload(token, &out); err != nil {
		return 0, err
	}
	if out.Type != "profile" || out.ProfileID == 0 || time.Now().Unix() > out.Expires {
		return 0, errors.New("profile token expired or invalid")
	}
	return out.ProfileID, nil
}

// nonceStore remembers used join-token nonces until the tokens expire, which
// makes every join token single-use: a leaked or replayed token is useless.
type nonceStore struct {
	mu     sync.Mutex
	used   map[string]int64 // nonce -> expiry (unix seconds)
	pruned time.Time
}

// consume returns false if the nonce was already used.
func (n *nonceStore) consume(nonce string, expires int64) bool {
	now := time.Now()
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.used == nil {
		n.used = make(map[string]int64, 1024)
	}
	if now.Sub(n.pruned) > 30*time.Second {
		for k, exp := range n.used {
			if exp < now.Unix() {
				delete(n.used, k)
			}
		}
		n.pruned = now
	}
	if _, seen := n.used[nonce]; seen {
		return false
	}
	n.used[nonce] = expires
	return true
}
