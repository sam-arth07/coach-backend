package messaging

import (
	"math"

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

// ReplyRatePercent is the share of a coach's threads they have replied to,
// 0 without threads. internal/jobs uses it for the public tier, so the number
// a coach sees is the one they are ranked by.
func ReplyRatePercent(total, replied int64) int {
	if total <= 0 {
		return 0
	}
	return int(math.Round(100 * float64(replied) / float64(total)))
}
