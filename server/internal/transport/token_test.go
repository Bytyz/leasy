package transport

import (
	"strings"
	"testing"
)

func tamperPayload(token string) string {
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 || parts[0] == "" {
		return token + "x"
	}
	first := parts[0][0]
	replacement := byte('A')
	if first == 'A' {
		replacement = 'B'
	}
	return string(replacement) + parts[0][1:] + "." + parts[1]
}

func TestTokenRoundTrip(t *testing.T) {
	s := &Server{secret: []byte("test-secret")}
	token := s.issueToken(42, 777, "Тест", 3)
	p, err := s.verifyToken(token)
	if err != nil {
		t.Fatal(err)
	}
	if p.PlayerID != 42 || p.ProfileID != 777 || p.Name != "Тест" || p.Skin != 3 {
		t.Fatalf("payload = %+v", p)
	}
}

func TestTokenTamper(t *testing.T) {
	s := &Server{secret: []byte("test-secret")}
	token := s.issueToken(1, 2, "Snake", 0)
	if _, err := s.verifyToken(tamperPayload(token)); err == nil {
		t.Fatal("tampered token accepted")
	}
	if _, err := s.verifyToken("nonsense"); err == nil {
		t.Fatal("malformed token accepted")
	}
}

func TestProfileToken(t *testing.T) {
	s := &Server{secret: []byte("test-secret")}
	token := s.issueProfileToken(12345)
	id, err := s.verifyProfileToken(token)
	if err != nil || id != 12345 {
		t.Fatalf("id=%d err=%v", id, err)
	}
	if _, err := s.verifyProfileToken(tamperPayload(token)); err == nil {
		t.Fatal("tampered profile token accepted")
	}
}

func TestTokenTypesAreNotInterchangeable(t *testing.T) {
	s := &Server{secret: []byte("test-secret")}
	join := s.issueToken(1, 2, "Snake", 0)
	if _, err := s.verifyProfileToken(join); err == nil {
		t.Fatal("join token accepted as profile token")
	}
	profile := s.issueProfileToken(2)
	if _, err := s.verifyToken(profile); err == nil {
		t.Fatal("profile token accepted as join token")
	}
}

func TestSanitizeName(t *testing.T) {
	cases := map[string]string{
		"":                          "leasy.fun",
		"  Vasya  ":                 "Vasya",
		"a\nb":                      "ab",
		"12345678901234567":         "1234567890123456",
		"a\u200eb\u061cc":           "abc",           // bidi marks
		"x\u200dy":                  "xy",            // zero-width joiner
		"z\u0301\u0301\u0301\u0301": "z\u0301\u0301", // Zalgo stacking capped
		"\u0301abc":                 "abc",           // leading combining mark
	}
	for in, want := range cases {
		if got := sanitizeName(in); got != want {
			t.Fatalf("sanitizeName(%q) = %q, want %q", in, got, want)
		}
	}
}
