// Random tokens (sessions and links) and backup codes. Both are long random
// values, so a plain SHA-256 is enough to store them; only the hash is kept.
// Issue: DEV-Johnstocker/chatwoot#1
package people

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"unicode"
)

const (
	tokenBytes      = 32
	backupCodeCount = 10
	backupCodeBytes = 10 // 80 bits, 16 base32 characters
)

// NewToken returns a token to give out and the hash to store.
func NewToken() (token string, hash [32]byte) {
	raw := make([]byte, tokenBytes)
	rand.Read(raw)
	token = base64.RawURLEncoding.EncodeToString(raw)
	return token, HashToken(token)
}

// HashToken is the stored form of a token.
func HashToken(token string) [32]byte {
	return sha256.Sum256([]byte(token))
}

// NewBackupCodes returns the codes to show once, as xxxx-xxxx-xxxx-xxxx, and
// the hashes to store.
func NewBackupCodes() (codes []string, hashes [][32]byte) {
	for range backupCodeCount {
		raw := make([]byte, backupCodeBytes)
		rand.Read(raw)
		text := strings.ToLower(b32.EncodeToString(raw))
		code := text[:4] + "-" + text[4:8] + "-" + text[8:12] + "-" + text[12:]
		codes = append(codes, code)
		hashes = append(hashes, HashBackupCode(code))
	}
	return codes, hashes
}

// HashBackupCode is the stored form of a backup code. Case, spaces and dashes
// of any kind are ignored: people retype these by hand, and notes apps turn "-"
// into a longer dash.
func HashBackupCode(code string) [32]byte {
	plain := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Pd, r) || unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, code)
	return sha256.Sum256([]byte(plain))
}
