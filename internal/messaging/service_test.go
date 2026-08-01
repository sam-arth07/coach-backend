package messaging

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// --- participantRole: this is the function that stands between a coachee
// and spoofing a message as sent by the coach (CLAUDE.md's "never trust a
// client-supplied field for who the caller is"), and between any
// non-participant and reading a thread they don't belong to. Get this wrong
// and it's a real information-disclosure or message-spoofing bug, not a
// cosmetic one. ---

func TestParticipantRole(t *testing.T) {
	coachID := uuid.New()
	coacheeID := uuid.New()
	strangerID := uuid.New()

	tests := []struct {
		name        string
		callerID    uuid.UUID
		wantIsCoach bool
		wantOK      bool
	}{
		{"caller is the coach", coachID, true, true},
		{"caller is the coachee", coacheeID, false, true},
		{"caller is neither participant", strangerID, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isCoach, ok := participantRole(tt.callerID, coachID, coacheeID)
			if isCoach != tt.wantIsCoach || ok != tt.wantOK {
				t.Errorf("participantRole(%s) = (%v, %v), want (%v, %v)",
					tt.name, isCoach, ok, tt.wantIsCoach, tt.wantOK)
			}
		})
	}
}

// A stranger must never be reported as "isCoach" just because the zero value
// of bool happens to be false==coachee-shaped — assert the ok=false case
// explicitly can't be mistaken for a legitimate coachee sender downstream.
func TestParticipantRole_NonParticipantIsNeverTreatedAsSender(t *testing.T) {
	coachID := uuid.New()
	coacheeID := uuid.New()
	stranger := uuid.New()

	isCoach, ok := participantRole(stranger, coachID, coacheeID)
	if ok {
		t.Fatalf("expected ok=false for a non-participant caller, got ok=true")
	}
	if isCoach {
		t.Fatalf("expected isCoach=false for a non-participant caller, got true")
	}
}

// Degenerate but real edge case: a user who is somehow both the coach and
// coachee value passed in (shouldn't happen given the schema, but the
// function must not panic or behave inconsistently). Coach match wins
// because it's checked first, and that's a deliberate, documented choice.
func TestParticipantRole_SameIDForBothSides(t *testing.T) {
	sameID := uuid.New()
	isCoach, ok := participantRole(sameID, sameID, sameID)
	if !ok || !isCoach {
		t.Fatalf("expected (isCoach=true, ok=true) when callerID matches both slots, got (%v, %v)", isCoach, ok)
	}
}

// --- decideCreateThreadOutcome: the idempotent-createThread branch decision.
// A bug here means either dropping a caller's firstMessage on a genuine
// create, or duplicating it on every retry of an idempotent request — both
// are data-integrity bugs the guide (§8) explicitly calls out as needing to
// be handled correctly ("idempotency conflicts should not be errors, return
// the existing resource"). ---

func TestDecideCreateThreadOutcome_NewRow(t *testing.T) {
	outcome := decideCreateThreadOutcome(true)

	if !outcome.InsertFirstMessage {
		t.Error("a genuinely new thread must insert the caller's firstMessage")
	}
	if outcome.StatusCode != http.StatusCreated {
		t.Errorf("a genuinely new thread must report 201 Created, got %d", outcome.StatusCode)
	}
}

func TestDecideCreateThreadOutcome_ConflictReturnsExisting(t *testing.T) {
	outcome := decideCreateThreadOutcome(false)

	if outcome.InsertFirstMessage {
		t.Error("a conflicting (already-existing) thread must NOT insert firstMessage again " +
			"-- doing so would duplicate the first message on every retry of the same idempotent POST /threads call")
	}
	if outcome.StatusCode != http.StatusOK {
		t.Errorf("an existing thread returned on conflict must report 200 OK (not an error, per guide §8), got %d", outcome.StatusCode)
	}
}

// Replaying the same idempotent create-thread call N times must only ever
// insert the first message on the very first call.
func TestDecideCreateThreadOutcome_RepeatedReplaysNeverReinsert(t *testing.T) {
	results := []bool{true, false, false, false} // 1st call creates it, rest are replays
	insertCount := 0
	for _, insertedNewRow := range results {
		if decideCreateThreadOutcome(insertedNewRow).InsertFirstMessage {
			insertCount++
		}
	}
	if insertCount != 1 {
		t.Fatalf("expected exactly 1 first-message insert across %d replayed create-thread calls, got %d", len(results), insertCount)
	}
}

// --- unreadFlagsAfterMessage / unreadForViewer: supporting logic for the
// same read/unread correctness guarantees, cheap to pin down alongside the
// above. ---

func TestUnreadFlagsAfterMessage(t *testing.T) {
	tests := []struct {
		name                string
		senderIsCoach       bool
		wantUnreadByCoach   bool
		wantUnreadByCoachee bool
	}{
		{"coach sends -> coach caught up, coachee has something new", true, false, true},
		{"coachee sends -> coachee caught up, coach has something new", false, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotCoach, gotCoachee := unreadFlagsAfterMessage(tt.senderIsCoach)
			if gotCoach != tt.wantUnreadByCoach || gotCoachee != tt.wantUnreadByCoachee {
				t.Errorf("unreadFlagsAfterMessage(%v) = (%v, %v), want (%v, %v)",
					tt.senderIsCoach, gotCoach, gotCoachee, tt.wantUnreadByCoach, tt.wantUnreadByCoachee)
			}
		})
	}
}

func TestUnreadForViewer(t *testing.T) {
	tests := []struct {
		name                                    string
		unreadByCoach, unreadByCoachee, asCoach bool
		want                                    bool
	}{
		{"coach viewer reads unread_by_coach", true, false, true, true},
		{"coach viewer ignores unread_by_coachee", false, true, true, false},
		{"coachee viewer reads unread_by_coachee", false, true, false, true},
		{"coachee viewer ignores unread_by_coach", true, false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := unreadForViewer(tt.unreadByCoach, tt.unreadByCoachee, tt.asCoach)
			if got != tt.want {
				t.Errorf("unreadForViewer(%v, %v, asCoach=%v) = %v, want %v",
					tt.unreadByCoach, tt.unreadByCoachee, tt.asCoach, got, tt.want)
			}
		})
	}
}

func TestTruncatePreview(t *testing.T) {
	short := "hello coach"
	if got := truncatePreview(short); got != short {
		t.Errorf("truncatePreview should not modify text under the limit, got %q", got)
	}

	long := ""
	for i := 0; i < 200; i++ {
		long += "a"
	}
	got := truncatePreview(long)
	if len([]rune(got)) != previewMaxLen {
		t.Errorf("truncatePreview should cut to %d runes, got %d", previewMaxLen, len([]rune(got)))
	}
}
