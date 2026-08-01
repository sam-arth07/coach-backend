package messaging

import (
	"net/http"

	"github.com/google/uuid"
)

// previewMaxLen bounds threads.last_message_preview — see the guide §5.7's
// "sensible truncation" note for POST /threads/{id}/messages.
const previewMaxLen = 140

// truncatePreview shortens text for storage as a thread's last-message
// preview. Truncates on a rune boundary (not a byte boundary) so multi-byte
// UTF-8 text — this is an India-market app, non-Latin scripts are a real
// case, not a hypothetical — never gets sliced mid-character.
func truncatePreview(text string) string {
	runes := []rune(text)
	if len(runes) <= previewMaxLen {
		return text
	}
	return string(runes[:previewMaxLen])
}

// participantRole derives the caller's relationship to a thread purely from
// IDs already loaded from the database (coachUserID/coacheeUserID off the
// threads row) — never from anything the client claims about itself in a
// request body.
//
// This is the single choke point for two separate rules in CLAUDE.md and the
// guide:
//   - "never trust a client-supplied field for who the caller is": this is
//     what POST /threads/{id}/messages calls instead of reading a
//     senderIsCoach field from the request body, which would let a coachee
//     spoof a message as sent by the coach.
//   - the 403-not-404 participant check on every thread-scoped endpoint
//     (GET .../messages, GET .../has-reply, POST .../messages): ok=false
//     means "authenticated, but not a participant in this thread" — the
//     caller is allowed to know the thread exists, just not to touch it.
func participantRole(callerID, coachUserID, coacheeUserID uuid.UUID) (isCoach, ok bool) {
	switch callerID {
	case coachUserID:
		return true, true
	case coacheeUserID:
		return false, true
	default:
		return false, false
	}
}

// unreadForViewer picks the single "unread" bool the QueryThread DTO exposes,
// relative to which side is asking. The DB stores unread_by_coach and
// unread_by_coachee as two separate columns deliberately — "unread" is
// relative to the viewer, not a global property of the thread.
func unreadForViewer(unreadByCoach, unreadByCoachee, asCoach bool) bool {
	if asCoach {
		return unreadByCoach
	}
	return unreadByCoachee
}

// unreadFlagsAfterMessage computes both unread columns after a new message
// is inserted: the sender's own side is (trivially) caught up, the other
// party now has something new to read.
func unreadFlagsAfterMessage(senderIsCoach bool) (unreadByCoach, unreadByCoachee bool) {
	if senderIsCoach {
		return false, true
	}
	return true, false
}

// createThreadOutcome is the branch decision of the idempotent create-thread
// flow (POST /threads, guide §5.7 + §8). It's kept as a pure function of "did
// INSERT ... ON CONFLICT (coach_user_id, coachee_user_id) DO NOTHING actually
// insert a new row" specifically so the two branches can be unit tested
// without a database.
//
// Getting this wrong in either direction is a data-integrity bug, not a
// cosmetic one:
//   - reporting a conflict as "created" would silently drop the caller's
//     firstMessage (repository.go only inserts it when InsertFirstMessage is
//     true) and would attempt to fetch a thread by an id that was never
//     assigned.
//   - reporting a genuine insert as "conflict" would leave a brand-new
//     thread with no first message and a stale (empty) preview/timestamp.
//   - inserting the first message on *every* replay (rather than gating on
//     this) would duplicate it each time the client retries the same
//     idempotent POST /threads call — exactly the bug the guide's §8
//     "idempotency conflicts should not be errors" note is warning against.
type createThreadOutcome struct {
	// InsertFirstMessage is true only for a genuinely new row. On conflict
	// (the thread already existed), the caller's firstMessage must NOT be
	// inserted — it was already recorded by whichever call created the
	// thread originally.
	InsertFirstMessage bool
	// StatusCode is 201 for a genuinely new thread, 200 for "here's the one
	// that already existed" — both are success responses; per guide §8,
	// idempotency conflicts are not errors.
	StatusCode int
}

func decideCreateThreadOutcome(insertedNewRow bool) createThreadOutcome {
	if insertedNewRow {
		return createThreadOutcome{InsertFirstMessage: true, StatusCode: http.StatusCreated}
	}
	return createThreadOutcome{InsertFirstMessage: false, StatusCode: http.StatusOK}
}
