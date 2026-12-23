// Package people holds what Pronto needs for a person's own sign-in. This file
// hashes and checks passwords with PBKDF2 from the standard library.
// Issue: DEV-Johnstocker/chatwoot#1
package people

import (
	"context"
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

	"golang.org/x/text/unicode/norm"
)

// Password length, counted in characters after NFKC normalisation so Thai and
// Latin text get the same rule.
const (
	MinPasswordRunes = 12
	MaxPasswordRunes = 128
)

const (
	// maxPasswordBytes stops a huge form field before any work is spent on it.
	// It is far above what MaxPasswordRunes characters can take.
	maxPasswordBytes = 4096

	hashScheme = "pbkdf2-sha256"
	hashRounds = 600_000
	saltBytes  = 16
	keyBytes   = 32
)

// ErrPasswordLength reports a new password that is too short or too long.
var ErrPasswordLength = fmt.Errorf("password must be %d to %d characters", MinPasswordRunes, MaxPasswordRunes)

// ErrBusy reports that other passwords were being hashed for as long as the
// caller could wait.
var ErrBusy = errors.New("too many sign-ins at once, try again")

// hashSlots lets one password hash run at a time: production has two CPUs, so
// two would let a flood of sign-ins take both from the bot.
var hashSlots = make(chan struct{}, 1)

var b64 = base64.RawStdEncoding

// HashPassword returns "pbkdf2-sha256$600000$<salt>$<key>" for a new password.
// ctx bounds the wait for a turn; work that has started runs to its end.
func HashPassword(ctx context.Context, pw string) (string, error) {
	if len(pw) > maxPasswordBytes {
		return "", ErrPasswordLength
	}
	pw = norm.NFKC.String(pw)
	if n := utf8.RuneCountInString(pw); n < MinPasswordRunes || n > MaxPasswordRunes {
		return "", ErrPasswordLength
	}
	salt := make([]byte, saltBytes)
	rand.Read(salt) // never fails: it stops the program instead
	key, err := derive(ctx, pw, salt)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return strings.Join([]string{hashScheme, strconv.Itoa(hashRounds), b64.EncodeToString(salt), b64.EncodeToString(key)}, "$"), nil
}

// CheckPassword reports whether pw is the password behind hash. A missing or
// damaged hash costs the same time as a real one, so the answer's delay does
// not show which accounts have a password. An error means nothing was checked.
func CheckPassword(ctx context.Context, hash, pw string) (bool, error) {
	if len(pw) > maxPasswordBytes {
		return false, nil
	}
	salt, want, valid := parseHash(hash)
	if !valid {
		salt, want = make([]byte, saltBytes), make([]byte, keyBytes)
	}
	got, err := derive(ctx, norm.NFKC.String(pw), salt)
	if err != nil {
		return false, fmt.Errorf("check password: %w", err)
	}
	return subtle.ConstantTimeCompare(got, want) == 1 && valid, nil
}

// parseHash accepts only what HashPassword writes. The round count must be ours
// exactly, so a damaged row cannot ask for unbounded work.
func parseHash(hash string) (salt, key []byte, ok bool) {
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != hashScheme || parts[1] != strconv.Itoa(hashRounds) {
		return nil, nil, false
	}
	salt, saltErr := b64.DecodeString(parts[2])
	key, keyErr := b64.DecodeString(parts[3])
	if errors.Join(saltErr, keyErr) != nil || len(salt) != saltBytes || len(key) != keyBytes {
		return nil, nil, false
	}
	return salt, key, true
}

func derive(ctx context.Context, pw string, salt []byte) ([]byte, error) {
	select {
	case hashSlots <- struct{}{}:
	case <-ctx.Done():
		return nil, ErrBusy
	}
	defer func() { <-hashSlots }()
	return pbkdf2.Key(sha256.New, pw, salt, hashRounds, keyBytes)
}
