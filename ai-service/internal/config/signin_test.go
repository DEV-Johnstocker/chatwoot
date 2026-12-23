package config

import (
	"encoding/base64"
	"strings"
	"testing"
)

// The settings of each person's own sign-in and of the client address.
// Issue: DEV-Johnstocker/chatwoot#1

var testKey = base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

// appEnv is a complete sign-in setup with the client address on.
func appEnv() map[string]string {
	env := requiredEnv()
	env["ADMIN_PASSWORD"] = "correct horse battery"
	env["DATABASE_URL"] = "postgres://u:p@db/ai"
	env["PRONTO_SECRET_KEY"] = testKey
	env["APP_LISTEN_ADDR"] = ":8090"
	env["APP_PUBLIC_URL"] = "https://app.example.com/"
	env["ADMIN_PUBLIC_URL"] = "https://team.example.com"
	return env
}

func TestConfig_App(t *testing.T) {
	// Arrange
	env := appEnv()

	// Act
	cfg, err := Load(lookupFrom(env))

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.PeopleSignIn() || cfg.AppListenAddr != ":8090" || len(cfg.SecretKey) != 32 ||
		cfg.AppPublicURL != "https://app.example.com" || cfg.AdminPublicURL != "https://team.example.com" {
		t.Fatalf("app %q %q %q, key %d bytes", cfg.AppListenAddr, cfg.AppPublicURL, cfg.AdminPublicURL, len(cfg.SecretKey))
	}
	if cfg.SMTPAddress != "" || cfg.SMTPPort != "587" {
		t.Fatalf("smtp %q %q", cfg.SMTPAddress, cfg.SMTPPort)
	}
}

func TestConfig_AppOnLocalHTTP(t *testing.T) {
	for _, address := range []string{"http://localhost:8090", "http://127.0.0.1:8090", "http://[::1]:8090"} {
		// Arrange
		env := appEnv()
		env["APP_PUBLIC_URL"], env["ADMIN_PUBLIC_URL"] = address, address

		// Act
		_, err := Load(lookupFrom(env))

		// Assert
		if err != nil {
			t.Errorf("%s: %v", address, err)
		}
	}
}

// Without a listener the people still sign in at /admin, so no client address
// is needed.
func TestConfig_SignInWithoutClientAddress(t *testing.T) {
	// Arrange
	env := appEnv()
	delete(env, "APP_LISTEN_ADDR")
	delete(env, "APP_PUBLIC_URL")

	// Act
	cfg, err := Load(lookupFrom(env))

	// Assert
	if err != nil || !cfg.PeopleSignIn() || cfg.AppListenAddr != "" {
		t.Fatalf("on %v, listener %q, %v", cfg.PeopleSignIn(), cfg.AppListenAddr, err)
	}
}

func TestConfig_AppRefused(t *testing.T) {
	cases := map[string]struct {
		change map[string]string // an empty value removes the variable
		names  string
	}{
		"listener without a database": {map[string]string{"DATABASE_URL": ""}, "DATABASE_URL"},
		"listener without a key":      {map[string]string{"PRONTO_SECRET_KEY": ""}, "PRONTO_SECRET_KEY"},
		"listener without its address": {
			map[string]string{"APP_PUBLIC_URL": ""}, "APP_PUBLIC_URL"},
		"key without a database": {map[string]string{"DATABASE_URL": "", "APP_LISTEN_ADDR": ""}, "DATABASE_URL"},
		"key without /admin":     {map[string]string{"ADMIN_PASSWORD": ""}, "ADMIN_PASSWORD"},
		"key without the team address": {
			map[string]string{"ADMIN_PUBLIC_URL": "", "APP_LISTEN_ADDR": ""}, "ADMIN_PUBLIC_URL"},
		"key too short": {map[string]string{"PRONTO_SECRET_KEY": base64.StdEncoding.EncodeToString([]byte("tooshortsecret"))}, "PRONTO_SECRET_KEY"},
		"key too long": {map[string]string{"PRONTO_SECRET_KEY": base64.StdEncoding.EncodeToString(
			[]byte("0123456789abcdef0123456789abcdefX"))}, "PRONTO_SECRET_KEY"},
		"key not base64":              {map[string]string{"PRONTO_SECRET_KEY": "not-base64-secretvalue!!"}, "PRONTO_SECRET_KEY"},
		"client address over http":    {map[string]string{"APP_PUBLIC_URL": "http://secretvalue.example.com"}, "APP_PUBLIC_URL"},
		"team address over http":      {map[string]string{"ADMIN_PUBLIC_URL": "http://secretvalue.example.com"}, "ADMIN_PUBLIC_URL"},
		"localhost look-alike":        {map[string]string{"APP_PUBLIC_URL": "http://localhost.secretvalue.example.com"}, "APP_PUBLIC_URL"},
		"address with a path":         {map[string]string{"ADMIN_PUBLIC_URL": "https://secretvalue.example.com/admin"}, "ADMIN_PUBLIC_URL"},
		"address with a query":        {map[string]string{"APP_PUBLIC_URL": "https://secretvalue.example.com?t=1"}, "APP_PUBLIC_URL"},
		"address with a user":         {map[string]string{"APP_PUBLIC_URL": "https://secretvalue@example.com"}, "APP_PUBLIC_URL"},
		"address without a host":      {map[string]string{"APP_PUBLIC_URL": "https:secretvalue"}, "APP_PUBLIC_URL"},
		"listener without a port":     {map[string]string{"APP_LISTEN_ADDR": "secretvalue"}, "APP_LISTEN_ADDR"},
		"listener on port 0":          {map[string]string{"APP_LISTEN_ADDR": "secretvalue:0"}, "APP_LISTEN_ADDR"},
		"listener port too high":      {map[string]string{"APP_LISTEN_ADDR": ":65536"}, "APP_LISTEN_ADDR"},
		"listener port not a number":  {map[string]string{"APP_LISTEN_ADDR": ":secretvalue"}, "APP_LISTEN_ADDR"},
		"a sender that is no address": {map[string]string{"SMTP_ADDRESS": "smtp.example.com", "MAIL_FROM": "secretvalue"}, "MAIL_FROM"},
		"a username without a server": {map[string]string{"SMTP_USERNAME": "secretvalue", "SMTP_PASSWORD": "secretvalue2"}, "SMTP_ADDRESS"},
		"mail without a sender":       {map[string]string{"SMTP_ADDRESS": "secretvalue.example.com", "MAIL_FROM": ""}, "MAIL_FROM"},
		"username without password":   {map[string]string{"SMTP_USERNAME": "secretvalue"}, "SMTP_PASSWORD"},
		"password without username":   {map[string]string{"SMTP_PASSWORD": "secretvalue"}, "SMTP_USERNAME"},
		"a port that is not one":      {map[string]string{"SMTP_ADDRESS": "smtp.example.com", "MAIL_FROM": "a@example.com", "SMTP_PORT": "secretvalue"}, "SMTP_PORT"},
		"a port in the address":       {map[string]string{"SMTP_ADDRESS": "secretvalue.example.com:587", "MAIL_FROM": "a@example.com"}, "SMTP_ADDRESS"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			env := appEnv()
			for k, v := range c.change {
				env[k] = v
				if v == "" {
					delete(env, k)
				}
			}

			// Act
			_, err := Load(lookupFrom(env))

			// Assert
			if err == nil || !strings.Contains(err.Error(), c.names) {
				t.Fatalf("got %v, want a refusal naming %s", err, c.names)
			}
			for _, v := range c.change {
				if v != "" && strings.Contains(err.Error(), v) {
					t.Fatalf("the value is in the error: %v", err)
				}
			}
			if strings.Contains(err.Error(), "secretvalue") {
				t.Fatalf("the value is in the error: %v", err)
			}
		})
	}
}

func TestConfig_Mail(t *testing.T) {
	// Arrange
	env := appEnv()
	env["SMTP_ADDRESS"], env["SMTP_PORT"] = "smtp.example.com", "465"
	env["SMTP_USERNAME"], env["SMTP_PASSWORD"] = "pronto", "word"
	env["MAIL_FROM"] = "Pronto <no-reply@example.com>"

	// Act
	cfg, err := Load(lookupFrom(env))

	// Assert
	if err != nil || cfg.SMTPAddress != "smtp.example.com" || cfg.SMTPPort != "465" ||
		cfg.SMTPUsername != "pronto" || cfg.SMTPPassword != "word" || cfg.MailFrom != "Pronto <no-reply@example.com>" {
		t.Fatalf("%q %q %q %q, %v", cfg.SMTPAddress, cfg.SMTPPort, cfg.SMTPUsername, cfg.MailFrom, err)
	}
}

// A sender alone is what the compose files pass on from Chatwoot's settings,
// STAGING's placeholder included: without a mail server it is not used.
func TestConfig_SenderWithoutMail(t *testing.T) {
	for _, from := range []string{"no-reply@example.com", "Staging <staging@example.invalid>", "not an address"} {
		// Arrange
		env := appEnv()
		env["MAIL_FROM"] = from

		// Act
		cfg, err := Load(lookupFrom(env))

		// Assert
		if err != nil || cfg.SMTPAddress != "" {
			t.Errorf("%q: %v", from, err)
		}
	}
}

// An existing deployment has none of these, and its env tab may already hold
// Chatwoot's SMTP settings: without the key they are not ai-service's concern.
func TestConfig_AppOff(t *testing.T) {
	cases := map[string]map[string]string{
		"nothing set":         {},
		"Chatwoot's SMTP":     {"SMTP_ADDRESS": "smtp.example.com", "SMTP_PORT": "587", "SMTP_USERNAME": "u", "SMTP_PASSWORD": "p"},
		"SMTP half set":       {"SMTP_USERNAME": "u"},
		"a database as today": {"DATABASE_URL": "postgres://u:p@db/ai"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			env := requiredEnv()
			for k, v := range extra {
				env[k] = v
			}

			// Act
			cfg, err := Load(lookupFrom(env))

			// Assert
			if err != nil || cfg.PeopleSignIn() || cfg.AppListenAddr != "" || cfg.SecretKey != nil {
				t.Fatalf("on %v, listener %q, %v", cfg.PeopleSignIn(), cfg.AppListenAddr, err)
			}
		})
	}
}

func TestConfig_PlatformToken(t *testing.T) {
	// Arrange
	with, without := requiredEnv(), requiredEnv()
	with["CHATWOOT_PLATFORM_TOKEN"] = " token "

	// Act
	on, onErr := Load(lookupFrom(with))
	off, offErr := Load(lookupFrom(without))

	// Assert: optional, and it does not stop a start without sign-in.
	if onErr != nil || offErr != nil || on.ChatwootPlatformToken != "token" || off.ChatwootPlatformToken != "" {
		t.Fatalf("%v %v", onErr, offErr)
	}
}
