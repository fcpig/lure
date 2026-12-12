// Package flags centralizes flag generation and hashing so that the
// challenge, instance and submission services never handle plaintext
// flags in more than one way. Plaintext flags must never be persisted
// or logged; only the hex-encoded SHA-256 digest is stored.
package flags

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var validFormat = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,31}\{[^\s{}]{1,220}\}$`)

// Normalize trims surrounding whitespace so that copy-paste artifacts
// do not cause false negatives. Flags are case-sensitive by design.
func Normalize(flag string) string {
	return strings.TrimSpace(flag)
}

// ValidFormat accepts the platform's case-sensitive PREFIX{value} Flag
// syntax. Validation is repeated server-side because browser-side checks are
// only a usability feature and can be bypassed by direct HTTP requests.
func ValidFormat(flag string) bool {
	flag = Normalize(flag)
	return utf8.RuneCountInString(flag) <= 255 && validFormat.MatchString(flag)
}

// Hash returns the hex encoded SHA-256 digest of the normalized flag.
func Hash(flag string) string {
	digest := sha256.Sum256([]byte(Normalize(flag)))
	return hex.EncodeToString(digest[:])
}

// Matches compares a candidate flag against a stored hash in constant time.
func Matches(candidate, storedHash string) bool {
	if storedHash == "" {
		return false
	}
	computed := Hash(candidate)
	return subtle.ConstantTimeCompare([]byte(computed), []byte(storedHash)) == 1
}

// Generate creates a dynamic per-progress flag with 128 bits of randomness.
func Generate() (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate flag: %w", err)
	}
	return "flag{" + hex.EncodeToString(buffer) + "}", nil
}
