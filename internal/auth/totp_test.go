package auth_test

import (
	"encoding/base32"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/auth"
)

// rfcSecret is the RFC 6238 SHA-1 test key "12345678901234567890".
var rfcSecret = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))

func TestTOTPMatchesRFC6238Vectors(t *testing.T) {
	// The RFC lists 8-digit codes; a 6-digit code is their last 6 digits.
	for _, tc := range []struct {
		unix int64
		code string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	} {
		at := time.Unix(tc.unix, 0)
		if got, err := auth.TOTPCode(rfcSecret, at); err != nil || got != tc.code {
			t.Errorf("TOTPCode(%d) = %q, %v; want %q", tc.unix, got, err, tc.code)
		}
		step, ok := auth.MatchTOTP(rfcSecret, tc.code, at)
		if !ok || step != tc.unix/30 {
			t.Errorf("MatchTOTP(%d) = %d, %v", tc.unix, step, ok)
		}
	}
}

func TestMatchTOTPAcceptsOneStepOfSkew(t *testing.T) {
	// "287082" belongs to step 1 (t in [30s, 60s)).
	if step, ok := auth.MatchTOTP(rfcSecret, "287082", time.Unix(89, 0)); !ok || step != 1 {
		t.Fatalf("one step late: %d %v", step, ok)
	}
	if step, ok := auth.MatchTOTP(rfcSecret, "287082", time.Unix(15, 0)); !ok || step != 1 {
		t.Fatalf("one step early: %d %v", step, ok)
	}
	if _, ok := auth.MatchTOTP(rfcSecret, "287082", time.Unix(119, 0)); ok {
		t.Fatal("two steps late must be rejected")
	}
	for _, bad := range []string{"", "28708", "2870822", "abcdef"} {
		if _, ok := auth.MatchTOTP(rfcSecret, bad, time.Unix(59, 0)); ok {
			t.Errorf("code %q accepted", bad)
		}
	}
	if _, ok := auth.MatchTOTP("not base32!", "287082", time.Unix(59, 0)); ok {
		t.Fatal("invalid secret accepted")
	}
}

func TestNewTOTPSecretAndURI(t *testing.T) {
	a, err := auth.NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := auth.NewTOTPSecret()
	if len(a) != 32 || a == b || strings.Contains(a, "=") {
		t.Fatalf("secrets %q %q: want 32 base32 chars, random, unpadded", a, b)
	}
	uri, err := url.Parse(auth.TOTPURI("k12r (k12r.example.com)", "alice", a))
	if err != nil {
		t.Fatal(err)
	}
	q := uri.Query()
	if uri.Scheme != "otpauth" || uri.Host != "totp" || q.Get("secret") != a || q.Get("issuer") != "k12r (k12r.example.com)" ||
		q.Get("digits") != "6" || q.Get("period") != "30" || !strings.HasSuffix(uri.Path, ":alice") {
		t.Fatalf("uri = %s", uri)
	}
}
