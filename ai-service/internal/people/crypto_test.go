package people

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"
)

// matches is CheckPassword with nobody else waiting for the slot.
func matches(t *testing.T, hash, pw string) bool {
	t.Helper()
	ok, err := CheckPassword(context.Background(), hash, pw)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestPassword(t *testing.T) {
	// Arrange
	const pw = "correct horse battery"

	// Act
	h, err := HashPassword(context.Background(), pw)
	if err != nil {
		t.Fatal(err)
	}
	other, err := HashPassword(context.Background(), pw)
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	if !strings.HasPrefix(h, "pbkdf2-sha256$600000$") || len(strings.Split(h, "$")) != 4 {
		t.Fatalf("hash form: %q", h)
	}
	if h == other {
		t.Error("two hashes of one password are the same: no salt")
	}
	if !matches(t, h, pw) {
		t.Error("the right password is refused")
	}
	if matches(t, h, "Correct horse battery") {
		t.Error("a wrong password is accepted")
	}
}

func TestPassword_Length(t *testing.T) {
	for name, pw := range map[string]string{
		"11 characters":  strings.Repeat("a", 11),
		"129 characters": strings.Repeat("a", 129),
		"11 Thai":        strings.Repeat("ก", 11),
		"over byte cap":  strings.Repeat("a", 1<<20),
	} {
		// Act
		h, err := HashPassword(context.Background(), pw)

		// Assert
		if !errors.Is(err, ErrPasswordLength) || h != "" {
			t.Errorf("%s: got %q, %v", name, h, err)
		}
	}

	// 12 Thai characters are 36 bytes: the limit counts characters.
	if _, err := HashPassword(context.Background(), strings.Repeat("ก", 12)); err != nil {
		t.Errorf("12 Thai characters: %v", err)
	}
}

func TestCheckPassword_DamagedHash(t *testing.T) {
	// Arrange: a hash that would match if the stored round count were obeyed.
	const pw = "correct horse battery"
	salt := []byte("0123456789abcdef")
	key, err := pbkdf2.Key(sha256.New, pw, salt, 1, 32)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawStdEncoding.EncodeToString
	// The start of the real key: it would match if the stored length were obeyed.
	full, err := pbkdf2.Key(sha256.New, pw, salt, 600_000, 32)
	if err != nil {
		t.Fatal(err)
	}
	ours := "pbkdf2-sha256$600000$" + b64(salt) + "$"
	for name, hash := range map[string]string{
		"empty":        "",
		"garbage":      "garbage",
		"other rounds": "pbkdf2-sha256$1$" + b64(salt) + "$" + b64(key),
		"bad base64":   "pbkdf2-sha256$600000$!!$!!",
		"empty key":    ours,
		"short key":    ours + b64(full[:16]),
	} {
		// Act and Assert
		if matches(t, hash, pw) {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPassword_OneHashAtATime(t *testing.T) {
	// Arrange: time one real hash, so "blocked" means clearly longer than that.
	if cap(hashSlots) != 1 {
		t.Fatalf("%d hashing slots, want 1: production has two CPUs", cap(hashSlots))
	}
	start := time.Now()
	if _, err := HashPassword(context.Background(), "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	wait := 3 * time.Since(start)
	hashSlots <- struct{}{} // the only slot is taken
	done := make(chan string, 2)
	go func() {
		_, _ = HashPassword(context.Background(), "correct horse battery")
		done <- "HashPassword"
	}()
	// An empty hash still has to derive, or timing would show who has no password.
	go func() {
		_, _ = CheckPassword(context.Background(), "", "correct horse battery")
		done <- "CheckPassword"
	}()
	// An over-long password must be turned away without any work.
	refused := make(chan bool, 1)
	go func() {
		ok, _ := CheckPassword(context.Background(), "", strings.Repeat("a", 1<<20))
		refused <- ok
	}()

	// Act and Assert
	select {
	case ok := <-refused:
		if ok {
			t.Error("over-long password accepted")
		}
	case <-time.After(5 * time.Second):
		t.Error("over-long password waited for a hashing slot")
	}
	waiting := 2
	select {
	case name := <-done:
		t.Errorf("%s ran while another hash held the slot", name)
		waiting--
	case <-time.After(wait):
	}
	<-hashSlots
	for range waiting {
		<-done
	}
}

func TestPassword_BusyWhenTheWaitEnds(t *testing.T) {
	// Arrange: the only slot is taken.
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	// Act
	h, errHash := HashPassword(ctx, "correct horse battery")
	ok, errCheck := CheckPassword(ctx, "", "correct horse battery")

	// Assert
	if h != "" || ok || !errors.Is(errHash, ErrBusy) || !errors.Is(errCheck, ErrBusy) {
		t.Fatalf("hash=%q,%v check=%v,%v", h, errHash, ok, errCheck)
	}
}

func TestPassword_SameThaiTextInAnotherUnicodeForm(t *testing.T) {
	// Arrange: SARA AM typed as one character.
	h, err := HashPassword(context.Background(), "น\u0e33ใจดีมากเลยครับ")
	if err != nil {
		t.Fatal(err)
	}

	// Act: the same text as NIKHAHIT + SARA AA.
	ok := matches(t, h, "น\u0e4d\u0e32ใจดีมากเลยครับ")

	// Assert
	if !ok {
		t.Fatal("the same text in another Unicode form is refused")
	}
}

var rfcSecret = []byte("12345678901234567890")

func TestTOTP_RFC6238Vectors(t *testing.T) {
	for unix, code := range map[int64]string{59: "287082", 1111111109: "081804", 2000000000: "279037"} {
		// Act
		step, ok := CheckTOTP(rfcSecret, code, time.Unix(unix, 0), 0)

		// Assert
		if !ok || step != unix/30 {
			t.Errorf("unix %d: step %d ok %v", unix, step, ok)
		}
	}
}

func TestTOTP_Window(t *testing.T) {
	// Arrange: "081804" belongs to the step of unix 1111111109.
	const code = "081804"
	const step = int64(1111111109 / 30)
	at := func(offset int64) time.Time { return time.Unix((step+offset)*30, 0) }
	cases := []struct {
		name     string
		code     string
		now      time.Time
		lastStep int64
		ok       bool
	}{
		{"one step late", code, at(1), 0, true},
		{"one step early", code, at(-1), 0, true},
		{"two steps late", code, at(2), 0, false},
		{"two steps early", code, at(-2), 0, false},
		{"replay", code, at(0), step, false},
		{"older than last used", code, at(0), step + 1, false},
		{"next after last used", code, at(0), step - 1, true},
		{"five digits", "08180", at(0), 0, false},
		{"leading zero dropped", "81804", at(0), 0, false},
		{"letter added", code + "a", at(0), 0, false},
		{"space added", code + " ", at(0), 0, false},
		{"empty", "", at(0), 0, false},
	}
	for _, c := range cases {
		// Act
		got, ok := CheckTOTP(rfcSecret, c.code, c.now, c.lastStep)

		// Assert
		want := int64(0)
		if c.ok {
			want = step
		}
		if ok != c.ok || got != want {
			t.Errorf("%s: step %d ok %v, want %d %v", c.name, got, ok, want, c.ok)
		}
	}
}

func TestTOTP_SecretOfWrongLength(t *testing.T) {
	now := time.Unix(1111111109, 0)
	for name, secret := range map[string][]byte{"nil": nil, "empty": {}, "short": rfcSecret[:19], "long": append([]byte("x"), rfcSecret...)} {
		// Arrange: the right code for this secret, which anyone could work out.
		code := totpCode(secret, now.Unix()/30)

		// Act
		step, ok := CheckTOTP(secret, code, now, 0)

		// Assert
		if ok || step != 0 {
			t.Errorf("%s secret: accepted", name)
		}
	}
}

func TestTOTPSecretForTheApp(t *testing.T) {
	// Act
	secret, other := NewTOTPSecret(), NewTOTPSecret()

	// Assert
	if len(secret) != 20 || bytes.Equal(secret, other) {
		t.Fatalf("secret length %d, or repeated", len(secret))
	}
	text := TOTPText(secret)
	back, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(text)
	if err != nil || !bytes.Equal(back, secret) {
		t.Errorf("typed text does not decode to the secret: %v", err)
	}
	want := "otpauth://totp/Pronto:ann@example.com?secret=" + text + "&issuer=Pronto"
	if got := TOTPURL(secret, "ann@example.com"); got != want {
		t.Errorf("url %q, want %q", got, want)
	}
	// An address must not be able to add its own query.
	if got := TOTPURL(secret, "a?secret=X#@example.com"); strings.Count(got, "?") != 1 || strings.Contains(got, "#") {
		t.Errorf("address not escaped: %q", got)
	}
}

func TestSealer(t *testing.T) {
	// Arrange
	s, err := NewSealer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte("a second-factor secret")

	// Act
	sealed := s.Seal(plain, 42)

	// Assert
	if bytes.Contains(sealed, plain) || bytes.Equal(sealed, s.Seal(plain, 42)) {
		t.Fatal("sealed text shows the plain text, or repeats")
	}
	if got, err := s.Open(sealed, 42); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("round trip: %q, %v", got, err)
	}
	if got, err := s.Open(sealed, 43); err == nil || got != nil {
		t.Error("opened for another person")
	}
	for _, i := range []int{0, len(sealed) / 2, len(sealed) - 1} {
		damaged := bytes.Clone(sealed)
		damaged[i] ^= 1
		if _, err := s.Open(damaged, 42); err == nil {
			t.Errorf("byte %d flipped: opened", i)
		}
	}
	if _, err := s.Open(sealed[:5], 42); err == nil {
		t.Error("cut-off text opened")
	}
	for _, n := range []int{0, 16, 31, 33} {
		if _, err := NewSealer(make([]byte, n)); err == nil {
			t.Errorf("a %d-byte key is accepted", n)
		}
	}
}

func TestToken(t *testing.T) {
	// Act
	token, hash := NewToken()
	other, _ := NewToken()

	// Assert
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		t.Fatalf("token %d bytes, %v", len(raw), err)
	}
	if token == other {
		t.Error("tokens repeat")
	}
	if hash != HashToken(token) || hash != sha256.Sum256([]byte(token)) {
		t.Error("hash does not match the token")
	}
}

func TestBackupCodes(t *testing.T) {
	// Act
	codes, hashes := NewBackupCodes()

	// Assert
	if len(codes) != 10 || len(hashes) != 10 {
		t.Fatalf("%d codes, %d hashes", len(codes), len(hashes))
	}
	form := regexp.MustCompile(`^[a-z2-7]{4}(-[a-z2-7]{4}){3}$`)
	seen := map[string]bool{}
	for i, c := range codes {
		if !form.MatchString(c) || seen[c] {
			t.Errorf("code %d: bad form or repeated", i)
		}
		seen[c] = true
		if hashes[i] != HashBackupCode(c) {
			t.Errorf("code %d: hash does not match", i)
		}
	}
}

func TestHashBackupCode_HowItIsTyped(t *testing.T) {
	// Arrange
	want := HashBackupCode("abcd-efgh-ijkl-mnop")

	// Act and Assert
	for _, typed := range []string{"ABCD-EFGH-IJKL-MNOP", "abcdefghijklmnop", " abcd efgh ijkl mnop\n",
		"abcd\u2013efgh\u2014ijkl\u2010mnop"} {
		if HashBackupCode(typed) != want {
			t.Errorf("%q: another hash", typed)
		}
	}
	if HashBackupCode("abcd-efgh-ijkl-mnoq") == want {
		t.Error("another code has the same hash")
	}
}
