// Package auth authenticates people: local passwords, OIDC, browser sessions and
// client certificates, and resolves them to k12r Users.
package auth

import (
	"errors"

	"golang.org/x/crypto/bcrypt"
)

const (
	MinPasswordLength = 12
	maxPasswordLength = 72 // bcrypt limit
	bcryptCost        = 12
)

var ErrWeakPassword = errors.New("password must have between 12 and 72 bytes")

// HashPassword returns the bcrypt hash of a password that meets the length policy.
func HashPassword(password string) ([]byte, error) {
	if len(password) < MinPasswordLength || len(password) > maxPasswordLength {
		return nil, ErrWeakPassword
	}
	return bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
}
