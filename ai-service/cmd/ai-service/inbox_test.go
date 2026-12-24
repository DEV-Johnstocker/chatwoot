package main

import (
	"log/slog"
	"testing"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/config"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/profile"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
)

func TestAdminInbox(t *testing.T) {
	// Arrange
	cfg := config.Config{ChatwootBaseURL: "https://chat.example.com", ChatwootReaderToken: "t"}

	// Act
	off := adminInbox(config.Config{ChatwootBaseURL: "https://chat.example.com"}, &profile.Postgres{}, nil, turns.New(5), slog.Default())
	bare := adminInbox(cfg, nil, nil, turns.New(5), slog.Default())
	full := adminInbox(cfg, &profile.Postgres{}, leadsStore(&profile.Postgres{}), turns.New(5), slog.Default())

	// Assert: what is missing is a nil interface, not a nil pointer in one.
	if off != nil {
		t.Error("without the reader's token there is no Inbox")
	}
	if bare == nil || bare.Chats == nil || bare.Chats.Logger == nil || bare.Files == nil || bare.Users != nil || bare.Stages != nil || bare.Quotes != nil || bare.Desk != nil {
		t.Errorf("without a database: %+v", bare)
	}
	if full.Users == nil || full.Stages == nil || full.Quotes == nil || full.Desk == nil || full.Desk.Sends == nil || full.Turns == nil || full.Desk.Turns != full.Turns {
		t.Errorf("with a database: %+v", full)
	}
}
