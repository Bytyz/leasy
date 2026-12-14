package transport

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

type tokenPayload struct {
	Type      string `json:"t"`
	PlayerID  uint32 `json:"p"`
	ProfileID uint32 `json:"f,omitempty"`
	Name      string `json:"n"`
	Skin      uint8  `json:"s"`
	Expires   int64  `json:"e"`
}

type profileTokenPayload struct {
	Type      string `json:"t"`
	ProfileID uint32 `json:"p"`
	Expires   int64  `json:"e"`
}

func (s *Server) signPayload(v any) string {
	raw, _ := json.Marshal(v)
	payload := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:16])
	return payload + "." + sig
}

func (s *Server) verifyPayload(token string, v any) error {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return errors.New("malformed token")
	}
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(parts[0]))
	want := mac.Sum(nil)[:16]
	got, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(got, want) {
		return errors.New("bad signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return errors.New("bad payload")
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return errors.New("bad payload")
	}
	return nil
}

func (s *Server) issueToken(id, profileID uint32, name string, skin uint8) string {
	return s.signPayload(tokenPayload{
		Type:      "join",
		PlayerID:  id,
		ProfileID: profileID,
		Name:      name,
		Skin:      skin,
		Expires:   time.Now().Add(2 * time.Minute).Unix(),
	})
}

func (s *Server) verifyToken(token string) (tokenPayload, error) {
	var out tokenPayload
	if err := s.verifyPayload(token, &out); err != nil {
		return out, err
	}
	if out.Type != "join" || out.PlayerID == 0 || time.Now().Unix() > out.Expires {
		return out, errors.New("token expired or invalid")
	}
	return out, nil
}

func (s *Server) issueProfileToken(profileID uint32) string {
	return s.signPayload(profileTokenPayload{
		Type:      "profile",
		ProfileID: profileID,
		Expires:   time.Now().AddDate(1, 0, 0).Unix(),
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
