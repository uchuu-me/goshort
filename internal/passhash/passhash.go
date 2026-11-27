// Package passhash provides password hashing helpers shared by link passwords
// and user accounts. It uses PBKDF2-HMAC-SHA256 from the Go standard library,
// so the server remains buildable with CGO_ENABLED=0.
package passhash

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	algorithm  = "pbkdf2-sha256"
	iterations = 210_000
	saltLen    = 16
	keyLen     = 32
	// MinPasswordLen is the minimum length for account passwords.
	MinPasswordLen = 8
	// MaxPasswordLen protects against CPU-exhaustion via huge inputs.
	MaxPasswordLen = 128
)

// ErrInvalidHash is returned when a stored hash cannot be parsed.
var ErrInvalidHash = errors.New("invalid password hash")

// ValidatePassword checks account password policy.
func ValidatePassword(password string) error {
	n := utf8.RuneCountInString(password)
	if n < MinPasswordLen {
		return fmt.Errorf("пароль должен содержать не меньше %d символов", MinPasswordLen)
	}
	if n > MaxPasswordLen {
		return fmt.Errorf("пароль должен содержать не больше %d символов", MaxPasswordLen)
	}
	return nil
}

// Hash derives a salted PBKDF2 hash in the form
// pbkdf2-sha256$<iterations>$<salt-b64>$<key-b64>.
func Hash(password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}

	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, keyLen)
	if err != nil {
		return "", fmt.Errorf("derive password hash: %w", err)
	}

	return fmt.Sprintf("%s$%d$%s$%s",
		algorithm,
		iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// Verify reports whether password matches the encoded hash in constant time.
func Verify(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != algorithm {
		return false
	}

	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > 2_000_000 {
		return false
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}

	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false
	}

	return subtle.ConstantTimeCompare(got, want) == 1
}

// IsHash reports whether s looks like a PBKDF2 hash produced by Hash.
func IsHash(s string) bool {
	return strings.HasPrefix(s, algorithm+"$")
}
