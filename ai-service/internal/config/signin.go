// Settings of each person's own sign-in (internal/people) and of the address
// clients use. All are optional: without PRONTO_SECRET_KEY the service and
// /admin behave as they did before people could sign in. An error names the
// variable and never its value.
// Issue: DEV-Johnstocker/chatwoot#1
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	netmail "net/mail"
	"net/url"
	"strconv"
	"strings"
)

const secretKeyBytes = 32

// PeopleSignIn reports whether people sign in as themselves: it needs the
// database that keeps them and the key that seals their one-time code secrets.
func (c Config) PeopleSignIn() bool { return len(c.SecretKey) > 0 && c.DatabaseURL != "" }

func loadSignIn(cfg *Config, get func(key, def string) string, errs []error) []error {
	cfg.AppListenAddr = get("APP_LISTEN_ADDR", "")
	var err error
	for _, v := range []struct {
		name string
		to   *string
	}{{"APP_PUBLIC_URL", &cfg.AppPublicURL}, {"ADMIN_PUBLIC_URL", &cfg.AdminPublicURL}} {
		if *v.to, err = publicURL(v.name, get(v.name, "")); err != nil {
			errs = append(errs, err)
		}
	}
	key := get("PRONTO_SECRET_KEY", "")
	if key != "" {
		b, err := base64.StdEncoding.DecodeString(key)
		if err != nil || len(b) != secretKeyBytes {
			errs = append(errs, errors.New("PRONTO_SECRET_KEY must be 32 bytes in base64 (openssl rand -base64 32)"))
		} else {
			cfg.SecretKey = b
		}
	}
	if cfg.AppListenAddr != "" {
		if !listenAddr(cfg.AppListenAddr) {
			errs = append(errs, errors.New("APP_LISTEN_ADDR must be host:port or :port, with a port from 1 to 65535"))
		}
		if key == "" {
			errs = append(errs, errors.New("APP_LISTEN_ADDR needs PRONTO_SECRET_KEY"))
		}
		if get("APP_PUBLIC_URL", "") == "" {
			errs = append(errs, errors.New("APP_LISTEN_ADDR needs APP_PUBLIC_URL"))
		}
	}
	if key == "" {
		if cfg.AppListenAddr != "" && cfg.DatabaseURL == "" {
			errs = append(errs, errors.New("APP_LISTEN_ADDR needs DATABASE_URL"))
		}
		return errs
	}
	if cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("PRONTO_SECRET_KEY needs DATABASE_URL"))
	}
	if cfg.AdminPassword == "" {
		errs = append(errs, errors.New("PRONTO_SECRET_KEY needs ADMIN_PASSWORD: the first person is invited from /admin"))
	}
	if get("ADMIN_PUBLIC_URL", "") == "" {
		errs = append(errs, errors.New("PRONTO_SECRET_KEY needs ADMIN_PUBLIC_URL: invitation links use it"))
	}
	return loadMail(cfg, get, errs)
}

// listenAddr reports whether raw is an address a server can listen on: a port
// number, with or without a host.
func listenAddr(raw string) bool {
	_, port, err := net.SplitHostPort(raw)
	return err == nil && portNumber(port)
}

func portNumber(raw string) bool {
	n, err := strconv.Atoi(raw)
	return err == nil && n >= 1 && n <= 65535
}

// publicURL accepts the scheme and host of an address people reach, without a
// trailing slash: https, or http on this machine only. Invitation and reset
// links are built from it, so anything else in it would end up in them.
func publicURL(name, raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	trimmed := strings.TrimRight(raw, "/")
	u, err := url.Parse(trimmed)
	if err == nil && u.Host != "" && u.User == nil && u.Path == "" && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" {
		local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
		if u.Scheme == "https" || u.Scheme == "http" && local {
			return trimmed, nil
		}
	}
	return "", fmt.Errorf("%s must be an https address without a path (http only for localhost)", name)
}

// loadMail reads the SMTP settings. They are read only with sign-in on: a
// deployment may already hold Chatwoot's under the same names.
func loadMail(cfg *Config, get func(key, def string) string, errs []error) []error {
	cfg.SMTPAddress = get("SMTP_ADDRESS", "")
	cfg.SMTPPort = get("SMTP_PORT", "587")
	cfg.SMTPUsername = get("SMTP_USERNAME", "")
	cfg.SMTPPassword = get("SMTP_PASSWORD", "")
	cfg.MailFrom = get("MAIL_FROM", "")
	if cfg.SMTPUsername != "" && cfg.SMTPPassword == "" {
		errs = append(errs, errors.New("SMTP_USERNAME needs SMTP_PASSWORD"))
	}
	if cfg.SMTPPassword != "" && cfg.SMTPUsername == "" {
		errs = append(errs, errors.New("SMTP_PASSWORD needs SMTP_USERNAME"))
	}
	// A sender alone is fine: the compose files pass Chatwoot's on.
	if cfg.SMTPAddress == "" {
		if cfg.SMTPUsername != "" || cfg.SMTPPassword != "" {
			errs = append(errs, errors.New("SMTP_USERNAME and SMTP_PASSWORD need SMTP_ADDRESS"))
		}
		return errs
	}
	if cfg.MailFrom == "" {
		errs = append(errs, errors.New("SMTP_ADDRESS needs MAIL_FROM"))
	} else if _, err := netmail.ParseAddress(cfg.MailFrom); err != nil {
		errs = append(errs, errors.New("MAIL_FROM must be an email address, bare or as Name <address>"))
	}
	if strings.Contains(cfg.SMTPAddress, ":") && net.ParseIP(cfg.SMTPAddress) == nil {
		errs = append(errs, errors.New("SMTP_ADDRESS must be a host without a port: set SMTP_PORT"))
	}
	if !portNumber(cfg.SMTPPort) {
		errs = append(errs, errors.New("SMTP_PORT must be a port number"))
	}
	return errs
}
