package messaging

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// Repository owns the threads/messages tables (CLAUDE.md's ownership-boundary
// convention: internal/messaging is the only package that writes to them).
// It holds the pool directly, not just a *sqlcgen.Queries, because several
// flows here (mark-read-on-fetch, idempotent create-thread) must run more
// than one statement atomically — see the pool.Begin usages below.
type Repository struct {
	pool *pgxpool.Pool
	q    *sqlcgen.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool, q: sqlcgen.New(pool)}
}

// ThreadWithNames is the read-model row backing QueryThread: a threads row
// plus the coach/coachee display names joined in at read time. See dto.go —
// these names are deliberately never denormalized onto threads.
type ThreadWithNames struct {
	ID                 uuid.UUID
	CoachUserID        uuid.UUID
	CoacheeUserID      uuid.UUID
	LastMessagePreview string
	LastMessageAt      pgtype.Timestamptz
	UnreadByCoach      bool
	UnreadByCoachee    bool
	CoachName          string
	CoacheeName        string
}

func fromListThreadsAsCoachRow(row sqlcgen.ListThreadsAsCoachRow) ThreadWithNames {
	return ThreadWithNames{
		ID:                 row.ID,
		CoachUserID:        row.CoachUserID,
		CoacheeUserID:      row.CoacheeUserID,
		LastMessagePreview: row.LastMessagePreview,
		LastMessageAt:      row.LastMessageAt,
		UnreadByCoach:      row.UnreadByCoach,
		UnreadByCoachee:    row.UnreadByCoachee,
		CoachName:          row.CoachName,
		CoacheeName:        row.CoacheeName,
	}
}

func fromListThreadsAsCoacheeRow(row sqlcgen.ListThreadsAsCoacheeRow) ThreadWithNames {
	return ThreadWithNames{
		ID:                 row.ID,
		CoachUserID:        row.CoachUserID,
		CoacheeUserID:      row.CoacheeUserID,
		LastMessagePreview: row.LastMessagePreview,
		LastMessageAt:      row.LastMessageAt,
		UnreadByCoach:      row.UnreadByCoach,
		UnreadByCoachee:    row.UnreadByCoachee,
		CoachName:          row.CoachName,
		CoacheeName:        row.CoacheeName,
	}
}

func fromGetThreadWithNamesByIDRow(row sqlcgen.GetThreadWithNamesByIDRow) ThreadWithNames {
	return ThreadWithNames{
		ID:                 row.ID,
		CoachUserID:        row.CoachUserID,
		CoacheeUserID:      row.CoacheeUserID,
		LastMessagePreview: row.LastMessagePreview,
		LastMessageAt:      row.LastMessageAt,
		UnreadByCoach:      row.UnreadByCoach,
		UnreadByCoachee:    row.UnreadByCoachee,
		CoachName:          row.CoachName,
		CoacheeName:        row.CoacheeName,
	}
}

func fromGetThreadWithNamesByCoachAndCoacheeRow(row sqlcgen.GetThreadWithNamesByCoachAndCoacheeRow) ThreadWithNames {
	return ThreadWithNames{
		ID:                 row.ID,
		CoachUserID:        row.CoachUserID,
		CoacheeUserID:      row.CoacheeUserID,
		LastMessagePreview: row.LastMessagePreview,
		LastMessageAt:      row.LastMessageAt,
		UnreadByCoach:      row.UnreadByCoach,
		UnreadByCoachee:    row.UnreadByCoachee,
		CoachName:          row.CoachName,
		CoacheeName:        row.CoacheeName,
	}
}

// ListThreadsAsCoach returns the paginated threads where callerID is the
// coach, ordered by last_message_at desc, plus the total count for the
// pagination envelope.
func (r *Repository) ListThreadsAsCoach(ctx context.Context, coachUserID uuid.UUID, limit, offset int32) ([]ThreadWithNames, int64, error) {
	rows, err := r.q.ListThreadsAsCoach(ctx, sqlcgen.ListThreadsAsCoachParams{
		CoachUserID: coachUserID,
		Limit:       limit,
		Offset:      offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list threads as coach: %w", err)
	}
	total, err := r.q.CountThreadsAsCoach(ctx, coachUserID)
	if err != nil {
		return nil, 0, fmt.Errorf("count threads as coach: %w", err)
	}
	out := make([]ThreadWithNames, len(rows))
	for i, row := range rows {
		out[i] = fromListThreadsAsCoachRow(row)
	}
	return out, total, nil
}

// ListThreadsAsCoachee is the coachee-side mirror of ListThreadsAsCoach.
func (r *Repository) ListThreadsAsCoachee(ctx context.Context, coacheeUserID uuid.UUID, limit, offset int32) ([]ThreadWithNames, int64, error) {
	rows, err := r.q.ListThreadsAsCoachee(ctx, sqlcgen.ListThreadsAsCoacheeParams{
		CoacheeUserID: coacheeUserID,
		Limit:         limit,
		Offset:        offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list threads as coachee: %w", err)
	}
	total, err := r.q.CountThreadsAsCoachee(ctx, coacheeUserID)
	if err != nil {
		return nil, 0, fmt.Errorf("count threads as coachee: %w", err)
	}
	out := make([]ThreadWithNames, len(rows))
	for i, row := range rows {
		out[i] = fromListThreadsAsCoacheeRow(row)
	}
	return out, total, nil
}

// GetThreadByID fetches the bare thread row (no name joins) — used by the
// participant-check path shared by GET .../messages, GET .../has-reply, and
// POST .../messages, none of which need display names.
func (r *Repository) GetThreadByID(ctx context.Context, id uuid.UUID) (sqlcgen.Thread, error) {
	t, err := r.q.GetThreadByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return sqlcgen.Thread{}, apierror.NotFound("thread not found")
	}
	if err != nil {
		return sqlcgen.Thread{}, fmt.Errorf("get thread by id: %w", err)
	}
	return t, nil
}

// ListMessages returns the full message history for a thread, oldest first.
// No pagination — per the guide §5.7, full thread history is fine at this
// scale.
func (r *Repository) ListMessages(ctx context.Context, threadID uuid.UUID) ([]sqlcgen.Message, error) {
	msgs, err := r.q.ListMessagesByThread(ctx, threadID)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	return msgs, nil
}

// MarkReadAndListMessages marks the thread read for the given side and
// returns its full message history, atomically (one transaction) so the
// "mark read" write and the "here's what you read" response never diverge.
// callerIsCoach must already have been derived via participantRole — this
// method trusts the flag it's given rather than re-deriving it.
func (r *Repository) MarkReadAndListMessages(ctx context.Context, threadID uuid.UUID, callerIsCoach bool) ([]sqlcgen.Message, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) // no-op once Commit succeeds

	qtx := r.q.WithTx(tx)

	if callerIsCoach {
		if err := qtx.MarkThreadReadByCoach(ctx, threadID); err != nil {
			return nil, fmt.Errorf("mark thread read by coach: %w", err)
		}
	} else {
		if err := qtx.MarkThreadReadByCoachee(ctx, threadID); err != nil {
			return nil, fmt.Errorf("mark thread read by coachee: %w", err)
		}
	}

	msgs, err := qtx.ListMessagesByThread(ctx, threadID)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return msgs, nil
}

// HasCoachReply reports whether any message in the thread was sent by the
// coach. Deliberately read-only — no mark-read side effect — so the
// reply-rate dashboard stat can poll it without disturbing the coachee's
// unread state (guide §5.7).
func (r *Repository) HasCoachReply(ctx context.Context, threadID uuid.UUID) (bool, error) {
	has, err := r.q.HasCoachReply(ctx, threadID)
	if err != nil {
		return false, fmt.Errorf("has coach reply: %w", err)
	}
	return has, nil
}

// SendMessage inserts a message and updates the thread's preview/timestamp/
// unread flags atomically. senderIsCoach must already have been derived via
// participantRole from the caller's session, never taken from the request
// body.
func (r *Repository) SendMessage(ctx context.Context, threadID uuid.UUID, senderIsCoach bool, text string) (sqlcgen.Message, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return sqlcgen.Message{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	qtx := r.q.WithTx(tx)

	msg, err := qtx.InsertMessage(ctx, sqlcgen.InsertMessageParams{
		ThreadID:      threadID,
		SenderIsCoach: senderIsCoach,
		Text:          text,
	})
	if err != nil {
		return sqlcgen.Message{}, fmt.Errorf("insert message: %w", err)
	}

	unreadByCoach, unreadByCoachee := unreadFlagsAfterMessage(senderIsCoach)
	if err := qtx.UpdateThreadAfterMessage(ctx, sqlcgen.UpdateThreadAfterMessageParams{
		ID:                 threadID,
		LastMessagePreview: truncatePreview(text),
		UnreadByCoach:      unreadByCoach,
		UnreadByCoachee:    unreadByCoachee,
	}); err != nil {
		return sqlcgen.Message{}, fmt.Errorf("update thread after message: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return sqlcgen.Message{}, fmt.Errorf("commit tx: %w", err)
	}
	return msg, nil
}

// CoachExists reports whether coachUserID has a coach_profiles row — used to
// validate POST /threads' coachId before doing anything else (404 if not).
func (r *Repository) CoachExists(ctx context.Context, coachUserID uuid.UUID) (bool, error) {
	exists, err := r.q.CoachProfileExistsForThread(ctx, coachUserID)
	if err != nil {
		return false, fmt.Errorf("coach profile exists: %w", err)
	}
	return exists, nil
}

// CreateThreadResult is the outcome of the idempotent create-thread flow.
type CreateThreadResult struct {
	Thread ThreadWithNames
	// Created is true only for a genuinely new thread (caller should get
	// 201); false means an existing thread was returned as-is (200) — see
	// decideCreateThreadOutcome in service.go.
	Created bool
}

// CreateThreadIdempotent implements POST /threads' idempotency requirement
// (guide §5.7 + §8): repeated calls with the same (coachId, caller) pair
// must return the existing thread, not error and not fork a duplicate.
//
// The whole flow — the INSERT ... ON CONFLICT DO NOTHING, the conditional
// first-message insert, and the follow-up read of the resulting row — runs
// in one transaction so a concurrent duplicate call can never observe a
// half-written thread (e.g. a thread row with no first message yet).
func (r *Repository) CreateThreadIdempotent(ctx context.Context, coachUserID, coacheeUserID uuid.UUID, firstMessage string) (CreateThreadResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return CreateThreadResult{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	qtx := r.q.WithTx(tx)

	id, err := qtx.InsertThreadIfNotExists(ctx, sqlcgen.InsertThreadIfNotExistsParams{
		CoachUserID:   coachUserID,
		CoacheeUserID: coacheeUserID,
	})
	insertedNewRow := true
	if errors.Is(err, pgx.ErrNoRows) {
		// ON CONFLICT DO NOTHING with no matching row returned means the
		// unique (coach_user_id, coachee_user_id) pair already existed.
		insertedNewRow = false
	} else if err != nil {
		return CreateThreadResult{}, fmt.Errorf("insert thread if not exists: %w", err)
	}

	outcome := decideCreateThreadOutcome(insertedNewRow)

	var result ThreadWithNames
	if outcome.InsertFirstMessage {
		if _, err := qtx.InsertMessage(ctx, sqlcgen.InsertMessageParams{
			ThreadID:      id,
			SenderIsCoach: false, // POST /threads is coachee-only, guide §5.7
			Text:          firstMessage,
		}); err != nil {
			return CreateThreadResult{}, fmt.Errorf("insert first message: %w", err)
		}

		unreadByCoach, unreadByCoachee := unreadFlagsAfterMessage(false)
		if err := qtx.UpdateThreadAfterMessage(ctx, sqlcgen.UpdateThreadAfterMessageParams{
			ID:                 id,
			LastMessagePreview: truncatePreview(firstMessage),
			UnreadByCoach:      unreadByCoach,
			UnreadByCoachee:    unreadByCoachee,
		}); err != nil {
			return CreateThreadResult{}, fmt.Errorf("update new thread after first message: %w", err)
		}

		row, err := qtx.GetThreadWithNamesByID(ctx, id)
		if err != nil {
			return CreateThreadResult{}, fmt.Errorf("get new thread: %w", err)
		}
		result = fromGetThreadWithNamesByIDRow(row)
	} else {
		// Conflict: an existing thread already owns this (coach, coachee)
		// pair. Do NOT insert firstMessage again — just read back what's
		// there, unmodified.
		row, err := qtx.GetThreadWithNamesByCoachAndCoachee(ctx, sqlcgen.GetThreadWithNamesByCoachAndCoacheeParams{
			CoachUserID:   coachUserID,
			CoacheeUserID: coacheeUserID,
		})
		if err != nil {
			return CreateThreadResult{}, fmt.Errorf("get existing thread: %w", err)
		}
		result = fromGetThreadWithNamesByCoachAndCoacheeRow(row)
	}

	if err := tx.Commit(ctx); err != nil {
		return CreateThreadResult{}, fmt.Errorf("commit tx: %w", err)
	}
	return CreateThreadResult{Thread: result, Created: outcome.InsertFirstMessage}, nil
}
