package leads

import (
	"context"
	"testing"
)

// The stage of one chat, for the Inbox. Issue: DEV-Johnstocker/chatwoot#1
func TestPostgres_StageOfOneChat(t *testing.T) {
	// Arrange
	db := openDB(t)
	ctx := context.Background()
	for _, c := range []Contact{{AccountID: 1, ConversationID: 10, Name: "Ann"}, {AccountID: 2, ConversationID: 10, Name: "Other"}} {
		if err := db.Customer(ctx, c, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Replied(ctx, 1, 10, "Course", true); err != nil {
		t.Fatal(err)
	}

	// Act
	mine, err1 := db.StageOf(ctx, 1, 10)
	other, err2 := db.StageOf(ctx, 2, 10)
	none, err3 := db.StageOf(ctx, 1, 99)

	// Assert
	if err1 != nil || err2 != nil || err3 != nil {
		t.Fatal(err1, err2, err3)
	}
	if mine != StageQuoted || other != StageAsked || none != "" {
		t.Fatalf("mine %q other %q none %q", mine, other, none)
	}
}
