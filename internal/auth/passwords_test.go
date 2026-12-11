package auth_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/lbernardo/k12r/internal/auth"
)

func TestCheckPassword(t *testing.T) {
	tests := []struct {
		name     string
		password string
		avoid    []string
		wantErr  string // substring of the reason; empty means accepted
	}{
		{name: "eight characters, four kinds", password: "Tr0ub&dX"},
		{name: "eight characters, three kinds", password: "kT9#mQ2x"},
		{name: "long passphrase, two kinds", password: "correct horse battery"},
		{name: "twelve letters and digits", password: "blue7river42x"},
		{name: "generated style", password: "qT7_xk2LpV-9mZc4Rw8Ns1Ya"},
		{name: "too short", password: "Ab1!xyz", wantErr: "at least 8"},
		{name: "empty", password: "", wantErr: "at least 8"},
		{name: "too long", password: strings.Repeat("aB3$", 19), wantErr: "at most 72"},
		{name: "only lower case, short", password: "qwfpgjlu", wantErr: "three of"},
		{name: "two kinds, short", password: "qwfpgj12", wantErr: "three of"},
		{name: "only letters, long", password: "qwfpgjluyzxcvb", wantErr: "letters with digits"},
		{name: "few different characters", password: "aaAA11aa", wantErr: "five different"},
		{name: "common", password: "Password1", wantErr: "common"},
		{name: "common with separators", password: "P@ssw0rd", wantErr: "common"},
		{name: "common in Portuguese", password: "Senha123", wantErr: "common"},
		{name: "repeated pattern", password: "Ab1!Ab1!Ab1!", wantErr: "repeating"},
		{name: "sequence", password: "Abcdef12345", wantErr: "sequences"},
		{name: "descending sequence", password: "Zyxwvu9876", wantErr: "sequences"},
		{name: "contains the user name", password: "alice-Rides-9-Bikes", avoid: []string{"alice"}, wantErr: "user name"},
		{name: "short names are ignored", password: "xB7!kQ2mZp", avoid: []string{"al", ""}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := auth.CheckPassword(tc.password, tc.avoid...)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("CheckPassword(%q) = %v, want accepted", tc.password, err)
				}
				return
			}
			if !errors.Is(err, auth.ErrWeakPassword) {
				t.Fatalf("CheckPassword(%q) = %v, want ErrWeakPassword", tc.password, err)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("CheckPassword(%q) = %q, want a reason containing %q", tc.password, err, tc.wantErr)
			}
		})
	}
}
