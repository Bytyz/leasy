package transport

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func FuzzVerifyPayload(f *testing.F) {
	s := &Server{secret: []byte("fuzz-secret-fuzz-secret-fuzz-sec")}
	f.Add(s.issueToken(1, 2, "Snake", 3))
	f.Add(s.issueProfileToken(9))
	f.Add("a.b.c")
	f.Add("")
	f.Fuzz(func(t *testing.T, token string) {
		// Must never panic, and a forged token must never verify.
		if p, err := s.verifyToken(token); err == nil {
			if p.Nonce == "" || p.PlayerID == 0 {
				t.Fatalf("invalid payload verified: %+v", p)
			}
		}
		_, _ = s.verifyProfileToken(token)
	})
}

func FuzzSanitizeName(f *testing.F) {
	for _, seed := range []string{"Vasya", "a‮b", "ź́́", "  ", "\x00\x01", "🐍🐍🐍"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, in string) {
		out := sanitizeName(in)
		if !utf8.ValidString(out) && utf8.ValidString(in) {
			t.Fatalf("invalid UTF-8 from valid input: %q", out)
		}
		if out == "" || out != strings.TrimSpace(out) {
			t.Fatalf("bad name %q", out)
		}
		base := 0
		for _, r := range out {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				t.Fatalf("control/format rune %U survived in %q", r, out)
			}
			if !unicode.In(r, unicode.Mn, unicode.Me) {
				base++
			}
		}
		if base > 16 {
			t.Fatalf("name too long: %q", out)
		}
	})
}
