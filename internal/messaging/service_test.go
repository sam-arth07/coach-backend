package messaging

import (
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
