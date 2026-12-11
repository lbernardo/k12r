// Package auth authenticates people: local passwords, OIDC, browser sessions and
// client certificates, and resolves them to k12r Users.
package auth

import (
	"errors"
	"strings"
	"unicode"

	"golang.org/x/crypto/bcrypt"
)

const (
	MinPasswordLength = 8
	maxPasswordLength = 72 // bcrypt limit
	bcryptCost        = 12

	// A password shorter than this must mix at least three kinds of characters;
	// from here on two are enough, because length does most of the work.
	longPasswordLength = 12
)

// ErrWeakPassword is wrapped by every password policy failure.
var ErrWeakPassword = errors.New("password is too weak")

// WeakPasswordError says why a password was refused, so people can fix it.
type WeakPasswordError struct{ Reason string }

func (e *WeakPasswordError) Error() string { return "password is too weak: " + e.Reason }
func (e *WeakPasswordError) Unwrap() error { return ErrWeakPassword }

func weak(reason string) error { return &WeakPasswordError{Reason: reason} }

// commonPasswords are refused outright, compared in lower case and without
// separators. It is a short list of the usual suspects, not a full dictionary.
var commonPasswords = map[string]bool{
	"password": true, "passw0rd": true, "p@ssw0rd": true, "p@ssword": true, "password1": true,
	"password12": true, "password123": true, "password1234": true, "senha123": true, "senha1234": true,
	"mudar123": true, "mudar1234": true, "admin123": true, "admin1234": true, "administrator": true,
	"qwerty123": true, "qwertyuiop": true, "qwerty1234": true, "letmein123": true, "welcome123": true,
	"iloveyou": true, "iloveyou1": true, "changeme": true, "changeme1": true, "changeme123": true,
	"trustno1": true, "abc12345": true, "abcd1234": true, "abcdefgh": true, "abcdefg1": true,
	"12345678": true, "123456789": true, "1234567890": true, "11111111": true, "00000000": true,
	"kubernetes": true, "kubernetes1": true, "k12rk12r": true, "k12r1234": true, "k12radmin": true,
	"monkey123": true, "dragon123": true, "football1": true, "baseball1": true, "sunshine1": true,
}

// CheckPassword applies the password policy. avoid lists words the password must
// not contain, such as the user name; words shorter than three characters are ignored.
//
//   - 8 to 72 bytes (72 is bcrypt's limit)
//   - at least three of: lower case, upper case, digits, symbols; two once it has 12 characters
//   - at least five different characters
//   - not a common password, not a short pattern repeated, not mostly a sequence like abcd or 4321
//   - does not contain the user name
func CheckPassword(password string, avoid ...string) error {
	n := len(password)
	switch {
	case n < MinPasswordLength:
		return weak("use at least 8 characters")
	case n > maxPasswordLength:
		return weak("use at most 72 characters")
	}
	runes := []rune(password)

	var lower, upper, digit, other bool
	distinct := map[rune]bool{}
	for _, r := range runes {
		distinct[r] = true
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		default:
			other = true
		}
	}
	classes := 0
	for _, has := range []bool{lower, upper, digit, other} {
		if has {
			classes++
		}
	}
	need := 3
	if n >= longPasswordLength {
		need = 2
	}
	if classes < need {
		if need == 3 {
			return weak("mix at least three of: lower case, upper case, digits and symbols, or use 12 characters or more")
		}
		return weak("mix letters with digits or symbols")
	}
	if isRepeatedPattern(runes) {
		return weak("avoid repeating a short pattern")
	}
	if len(distinct) < 5 {
		return weak("use at least five different characters")
	}

	folded := foldPassword(password)
	if commonPasswords[folded] {
		return weak("this is a very common password")
	}
	if sequenceShare(runes) > 0.5 {
		return weak("avoid sequences such as abcd or 1234")
	}
	for _, word := range avoid {
		word = strings.ToLower(strings.TrimSpace(word))
		if len([]rune(word)) >= 3 && strings.Contains(strings.ToLower(password), word) {
			return weak("do not include the user name")
		}
	}
	return nil
}

// foldPassword lower-cases and drops separators so "Pass-Word_1" matches "password1".
func foldPassword(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '@' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isRepeatedPattern reports whether the password is a block of up to four
// characters repeated, like "ab12ab12ab12".
func isRepeatedPattern(r []rune) bool {
	for size := 1; size <= 4 && size*2 <= len(r); size++ {
		if len(r)%size != 0 {
			continue
		}
		repeated := true
		for i := size; i < len(r); i++ {
			if r[i] != r[i-size] {
				repeated = false
				break
			}
		}
		if repeated {
			return true
		}
	}
	return false
}

// sequenceShare is the fraction of characters that continue an ascending or
// descending run (abc, 321) from the previous one, or repeat it.
func sequenceShare(r []rune) float64 {
	if len(r) < 2 {
		return 0
	}
	steps := 0
	for i := 1; i < len(r); i++ {
		d := unicode.ToLower(r[i]) - unicode.ToLower(r[i-1])
		if d == 0 || d == 1 || d == -1 {
			steps++
		}
	}
	return float64(steps) / float64(len(r)-1)
}

// HashPassword returns the bcrypt hash of a password that meets the policy.
func HashPassword(password string, avoid ...string) ([]byte, error) {
	if err := CheckPassword(password, avoid...); err != nil {
		return nil, err
	}
	return bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
}
