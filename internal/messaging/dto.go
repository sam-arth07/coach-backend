package messaging

// QueryThread mirrors the client's QueryThread data class (guide §3) exactly
// — field names/types are load-bearing for the client's JSON decoding.
//
// coachName/coacheeName are NOT columns on threads; they're joined from
// coach_profiles.name / coachee_profiles.name at read time (see
// repository.go) so profile edits show up immediately without a denormalized
// copy to keep in sync.
type QueryThread struct {
	ID          string `json:"id"`
	CoachID     string `json:"coachId"`
	CoachName   string `json:"coachName"`
	CoacheeName string `json:"coacheeName"`
	// PhotoRef is the other person's photo, null if they have none.
	PhotoRef             *string `json:"photoRef"`
	LastMessagePreview   string  `json:"lastMessagePreview"`
	LastMessageAtEpochMs int64   `json:"lastMessageAtEpochMs"`
	// Unread is computed per-request from whichever of
	// unread_by_coach/unread_by_coachee applies to the viewer — see
	// unreadForViewer in service.go. It is never a stored column itself.
	Unread bool `json:"unread"`
	// SeenUntilEpochMs is when the newest message was sent, if the other person
	// has been shown all of them, null if not. A time rather than a yes or no,
	// so that a client that holds an old answer can't take it for a later message.
	SeenUntilEpochMs *int64 `json:"seenUntilEpochMs"`
	// AccountDeleted is true once the other person deleted their account. The
	// conversation can still be read, but nothing can be sent in it.
	AccountDeleted bool `json:"accountDeleted"`
}

// QueryMessage mirrors the client's QueryMessage data class (guide §3).
type QueryMessage struct {
	ID       string `json:"id"`
	ThreadID string `json:"threadId"`
	// SenderIsCoach is always derived server-side from the sender's actual
	// DB relationship to the thread at send time — never trusted from a
	// client request body. See participantRole in service.go.
	SenderIsCoach bool   `json:"senderIsCoach"`
	Text          string `json:"text"`
	// PhotoRef is set on a photo. Text then only says that it is one.
	PhotoRef *string `json:"photoRef"`
	// SuggestedStartsAtEpochMs is set when the coach proposes a session at that
	// time. It may have been booked since. Text says the same in words.
	SuggestedStartsAtEpochMs *int64 `json:"suggestedStartsAtEpochMs"`
	// WithdrawnStartsAtEpochMs is set when the coach takes back what they
	// suggested before for that time. A message of its own, so that an open chat,
	// which only gets what is new, learns of it.
	WithdrawnStartsAtEpochMs *int64 `json:"withdrawnStartsAtEpochMs"`
	SentAtEpochMs            int64  `json:"sentAtEpochMs"`
}

// ThreadStats is the coach home's summary of all their conversations.
type ThreadStats struct {
	Total   int64 `json:"total"`
	Unread  int64 `json:"unread"`
	Replied int64 `json:"replied"`
	// ReplyRatePercent is null without threads the coach could answer: "no data yet" is not 0%.
	ReplyRatePercent *int `json:"replyRatePercent"`
}

// listResponse is the standard pagination envelope (CLAUDE.md's pagination
// convention / guide §9): {"items": [...], "total": N}.
type listResponse[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
}
