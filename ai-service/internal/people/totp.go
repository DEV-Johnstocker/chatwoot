// Time-based one-time codes (RFC 6238: SHA-1, 6 digits, 30 seconds), the form
// every authenticator app reads.
// Issue: DEV-Johnstocker/chatwoot#1
package people

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"time"
)

const (
	totpSecretBytes = 20
	totpStepSeconds = 30
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a new random secret for one person.
func NewTOTPSecret() []byte {
	secret := make([]byte, totpSecretBytes)
	rand.Read(secret)
	return secret
}

// TOTPText is the secret as a person types it into an authenticator app.
func TOTPText(secret []byte) string {
	return b32.EncodeToString(secret)
}

// TOTPURL is the address behind the QR code. The email is escaped so it cannot
// add query values of its own.
func TOTPURL(secret []byte, email string) string {
	return "otpauth://totp/Pronto:" + url.PathEscape(email) + "?secret=" + TOTPText(secret) + "&issuer=Pronto"
}

// CheckTOTP accepts the code of the current step or one step either side, for
// clock drift. It returns the step used; the caller stores it and passes it back
// as lastStep, so a code cannot be used twice.
func CheckTOTP(secret []byte, code string, now time.Time, lastStep int64) (step int64, ok bool) {
	// HMAC takes an empty key too, and anyone can compute its codes, so a
	// missing or cut-off secret lets nobody in.
	if len(secret) != totpSecretBytes {
		return 0, false
	}
	current := now.Unix() / totpStepSeconds
	// Every step is compared, so timing does not show which one matched. Only
	// an exact 6-digit code can equal totpCode.
	for s := current - 1; s <= current+1; s++ {
		match := subtle.ConstantTimeCompare([]byte(code), []byte(totpCode(secret, s))) == 1
		if match && s > lastStep {
			step, ok = s, true
		}
	}
	return step, ok
}

// totpCode is HOTP (RFC 4226) with the time step as the counter.
func totpCode(secret []byte, step int64) string {
	mac := hmac.New(sha1.New, secret)
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(step)))
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:]) & 0x7fffffff
	return fmt.Sprintf("%06d", value%1_000_000)
}
