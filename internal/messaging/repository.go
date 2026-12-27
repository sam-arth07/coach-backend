package messaging

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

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
// flows here (send, create-or-append) must run more
// than one statement atomically — see the pool.Begin usages below.
type Repository struct {
	pool     *pgxpool.Pool
	q        *sqlcgen.Queries
	notifier Notifier
}

func NewRepository(pool *pgxpool.Pool, notifier Notifier) *Repository {
	return &Repository{pool: pool, q: sqlcgen.New(pool), notifier: notifier}
}

// Notifier tells the other side about a new message, inside the transaction
// that adds it. Implemented by internal/notification.
type Notifier interface {
	MessageAdded(ctx context.Context, tx pgx.Tx, thread ThreadWithNames, senderIsCoach bool) error
}

// errCoachNotAccepting answers an attempt to start a conversation with a coach
// who paused new coachees. The client tells it apart by its code.
var errCoachNotAccepting = apierror.New(http.StatusConflict, "COACH_NOT_ACCEPTING", "this coach is not accepting new coachees right now")

// errAccountDeleted answers a message to someone who deleted their account.
var errAccountDeleted = apierror.New(http.StatusConflict, "ACCOUNT_DELETED", "this account was deleted, so it can't receive messages")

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
	// NewestSentAt is when the newest message was sent.
	NewestSentAt pgtype.Timestamptz
	CoachName    string
	CoacheeName  string
	// CoachPhotoRef and CoacheePhotoRef are keys, null without a photo.
	CoachPhotoRef   *string
	CoacheePhotoRef *string
	AccountDeleted  bool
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
		NewestSentAt:       row.NewestSentAt,
		CoachName:          row.CoachName,
		CoacheeName:        row.CoacheeName,
		CoachPhotoRef:      row.CoachPhotoRef,
		CoacheePhotoRef:    row.CoacheePhotoRef,
		AccountDeleted:     row.AccountDeleted,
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
		NewestSentAt:       row.NewestSentAt,
		CoachName:          row.CoachName,
		CoacheeName:        row.CoacheeName,
		CoachPhotoRef:      row.CoachPhotoRef,
		CoacheePhotoRef:    row.CoacheePhotoRef,
		AccountDeleted:     row.AccountDeleted,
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
		NewestSentAt:       row.NewestSentAt,
		CoachName:          row.CoachName,
		CoacheeName:        row.CoacheeName,
		CoachPhotoRef:      row.CoachPhotoRef,
		CoacheePhotoRef:    row.CoacheePhotoRef,
		AccountDeleted:     row.AccountDeleted,
	}
}

// ListThreadsAsCoach returns the paginated threads where callerID is the
// coach and the coachee's name contains namePart, ordered by last_message_at desc, plus the total count for the
// pagination envelope.
func (r *Repository) ListThreadsAsCoach(ctx context.Context, coachUserID uuid.UUID, namePart string, limit, offset int32) ([]ThreadWithNames, int64, error) {
	rows, err := r.q.ListThreadsAsCoach(ctx, sqlcgen.ListThreadsAsCoachParams{
		CoachUserID: coachUserID,
		NamePart:    namePart,
		LimitCount:  limit,
		OffsetCount: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list threads as coach: %w", err)
	}
	total, err := r.q.CountThreadsAsCoach(ctx, sqlcgen.CountThreadsAsCoachParams{CoachUserID: coachUserID, NamePart: namePart})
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
func (r *Repository) ListThreadsAsCoachee(ctx context.Context, coacheeUserID uuid.UUID, namePart string, limit, offset int32) ([]ThreadWithNames, int64, error) {
	rows, err := r.q.ListThreadsAsCoachee(ctx, sqlcgen.ListThreadsAsCoacheeParams{
		CoacheeUserID: coacheeUserID,
		NamePart:      namePart,
		LimitCount:    limit,
		OffsetCount:   offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list threads as coachee: %w", err)
	}
	total, err := r.q.CountThreadsAsCoachee(ctx, sqlcgen.CountThreadsAsCoacheeParams{CoacheeUserID: coacheeUserID, NamePart: namePart})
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

// GetThreadWithNames is GetThreadByID with what a list of threads shows.
func (r *Repository) GetThreadWithNames(ctx context.Context, id uuid.UUID) (ThreadWithNames, error) {
	row, err := r.q.GetThreadWithNamesByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ThreadWithNames{}, apierror.NotFound("thread not found")
	}
	if err != nil {
		return ThreadWithNames{}, fmt.Errorf("get thread with names: %w", err)
	}
	return fromGetThreadWithNamesByIDRow(row), nil
}

// MarkReadAndListMessages marks the thread read for the given side and returns
// its messages, oldest first: all of them, or with after set only those that
// follow that message, which is what an open chat polls for.
// callerIsCoach must already have been derived via participantRole.
//
// The order matters. A message that arrives between the two statements is
// returned but stays flagged until the next read. The other way round it would
// be marked as read without anyone having been given it.
func (r *Repository) MarkReadAndListMessages(ctx context.Context, threadID uuid.UUID, callerIsCoach bool, after *uuid.UUID) ([]sqlcgen.Message, error) {
	var afterSeq int64
	if after != nil {
		var err error
		afterSeq, err = r.q.GetMessageSeq(ctx, sqlcgen.GetMessageSeqParams{ThreadID: threadID, ID: *after})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apierror.Validation("after must be the id of a message in this thread")
		}
		if err != nil {
			return nil, fmt.Errorf("get message seq: %w", err)
		}
	}

	markRead := r.q.MarkThreadReadByCoachee
	if callerIsCoach {
		markRead = r.q.MarkThreadReadByCoach
	}
	if err := markRead(ctx, threadID); err != nil {
		return nil, fmt.Errorf("mark thread read: %w", err)
	}

	var msgs []sqlcgen.Message
	var err error
	if after == nil {
		msgs, err = r.q.ListMessagesByThread(ctx, threadID)
	} else {
		msgs, err = r.q.ListMessagesAfter(ctx, sqlcgen.ListMessagesAfterParams{ThreadID: threadID, Seq: afterSeq})
	}
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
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

// CoachThreadStats summarises every thread of one coach.
func (r *Repository) CoachThreadStats(ctx context.Context, coachUserID uuid.UUID) (sqlcgen.GetCoachThreadStatsRow, error) {
	stats, err := r.q.GetCoachThreadStats(ctx, coachUserID)
	if err != nil {
		return sqlcgen.GetCoachThreadStatsRow{}, fmt.Errorf("coach thread stats: %w", err)
	}
	return stats, nil
}

// Body is what a message consists of: a text, a photo or a suggested time.
type Body struct {
	text        string
	photoKey    *string
	suggestedAt pgtype.Timestamptz
	withdrawnAt pgtype.Timestamptz
	// check runs once the conversation is locked, right before the message is stored.
	check func(ctx context.Context, tx pgx.Tx) error
}

func TextBody(text string) Body { return Body{text: text} }

// PhotoBody takes the photo's storage key. The text is the preview and the
// notification, and all that remains once the sender's photos are deleted.
func PhotoBody(key string) Body { return Body{text: "📷 Photo", photoKey: &key} }

// SuggestionBody proposes a session at startsAt. text says the same in words, for
// the preview, the notification and apps that don't show suggestions.
func SuggestionBody(startsAt time.Time, text string) Body {
	return Body{text: text, suggestedAt: pgtype.Timestamptz{Time: startsAt, Valid: true}}
}

// WithdrawalBody takes back the suggestion to meet at startsAt. check fails if
// there is none any more.
func WithdrawalBody(startsAt time.Time, text string, check func(context.Context, pgx.Tx) error) Body {
	return Body{text: text, withdrawnAt: pgtype.Timestamptz{Time: startsAt, Valid: true}, check: check}
}

// SendMessage adds a message to an existing thread. senderIsCoach must already
// have been derived via participantRole from the caller's session, never taken
// from the request body. If the sender already used requestID in this thread,
// it returns that earlier message with created false.
func (r *Repository) SendMessage(ctx context.Context, thread sqlcgen.Thread, senderIsCoach bool, body Body, requestID pgtype.UUID) (msg sqlcgen.Message, created bool, err error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return sqlcgen.Message{}, false, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	if err := refuseDeleted(ctx, r.q.WithTx(tx), thread.CoachUserID, thread.CoacheeUserID); err != nil {
		return sqlcgen.Message{}, false, err
	}
	msg, err = r.appendMessage(ctx, tx, thread.ID, senderIsCoach, body, requestID)
	if errors.Is(err, errAlreadySent) {
		// Undo the thread's new preview and unread flag along with it.
		if err := tx.Rollback(ctx); err != nil {
			return sqlcgen.Message{}, false, fmt.Errorf("rollback tx: %w", err)
		}
		msg, err = r.q.GetMessageByRequestID(ctx, sqlcgen.GetMessageByRequestIDParams{
			ThreadID: thread.ID, SenderIsCoach: senderIsCoach, RequestID: requestID,
		})
		if err != nil {
			return sqlcgen.Message{}, false, fmt.Errorf("get message by request id: %w", err)
		}
		return msg, false, nil
	}
	if err != nil {
		return sqlcgen.Message{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return sqlcgen.Message{}, false, fmt.Errorf("commit tx: %w", err)
	}
	return msg, true, nil
}

// SentMessage is what the sender already stored with requestID in this thread,
// nil if there is nothing.
func (r *Repository) SentMessage(ctx context.Context, threadID uuid.UUID, senderIsCoach bool, requestID pgtype.UUID) (*sqlcgen.Message, error) {
	return sentMessage(ctx, r.q, threadID, senderIsCoach, requestID)
}

func sentMessage(ctx context.Context, q *sqlcgen.Queries, threadID uuid.UUID, senderIsCoach bool, requestID pgtype.UUID) (*sqlcgen.Message, error) {
	if !requestID.Valid {
		return nil, nil
	}
	msg, err := q.GetMessageByRequestID(ctx, sqlcgen.GetMessageByRequestIDParams{
		ThreadID: threadID, SenderIsCoach: senderIsCoach, RequestID: requestID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get message by request id: %w", err)
	}
	return &msg, nil
}

func refuseDeleted(ctx context.Context, qtx *sqlcgen.Queries, coachUserID, coacheeUserID uuid.UUID) error {
	deleted, err := qtx.LockUsersForMessage(ctx, sqlcgen.LockUsersForMessageParams{
		CoachUserID: coachUserID, CoacheeUserID: coacheeUserID,
	})
	if err != nil {
		return fmt.Errorf("lock users: %w", err)
	}
	if slices.Contains(deleted, true) {
		return errAccountDeleted
	}
	return nil
}

// errAlreadySent is appendMessage's answer to a request id it has seen before.
// The caller must roll back.
var errAlreadySent = errors.New("message was already sent")

// appendMessage is the only way a message gets into a thread, so the other side
// is always notified. It needs the transaction: updating the thread first is
// what keeps messages in order, see MarkThreadMessaged in the queries.
func (r *Repository) appendMessage(ctx context.Context, tx pgx.Tx, threadID uuid.UUID, senderIsCoach bool, body Body, requestID pgtype.UUID) (sqlcgen.Message, error) {
	qtx := r.q.WithTx(tx)
	if err := qtx.MarkThreadMessaged(ctx, sqlcgen.MarkThreadMessagedParams{
		ID:            threadID,
		Preview:       truncatePreview(body.text),
		SenderIsCoach: senderIsCoach,
	}); err != nil {
		return sqlcgen.Message{}, fmt.Errorf("update thread: %w", err)
	}
	if body.check != nil {
		if err := body.check(ctx, tx); err != nil {
			// A repeated request may be what changed it, a moment ago.
			if sent, sentErr := sentMessage(ctx, qtx, threadID, senderIsCoach, requestID); sentErr == nil && sent != nil {
				return sqlcgen.Message{}, errAlreadySent
			}
			return sqlcgen.Message{}, err
		}
	}
	msg, err := qtx.InsertMessage(ctx, sqlcgen.InsertMessageParams{
		ThreadID:          threadID,
		SenderIsCoach:     senderIsCoach,
		Text:              body.text,
		PhotoKey:          body.photoKey,
		SuggestedStartsAt: body.suggestedAt,
		WithdrawnStartsAt: body.withdrawnAt,
		RequestID:         requestID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return sqlcgen.Message{}, errAlreadySent
	}
	if err != nil {
		return sqlcgen.Message{}, fmt.Errorf("insert message: %w", err)
	}
	thread, err := qtx.GetThreadWithNamesByID(ctx, threadID)
	if err != nil {
		return sqlcgen.Message{}, fmt.Errorf("get thread: %w", err)
	}
	if err := r.notifier.MessageAdded(ctx, tx, fromGetThreadWithNamesByIDRow(thread), senderIsCoach); err != nil {
		return sqlcgen.Message{}, fmt.Errorf("notify: %w", err)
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

// CreateThreadResult is the outcome of CreateOrAppendThread.
type CreateThreadResult struct {
	Thread ThreadWithNames
	// Created is true for a new thread (201), false when the message was added
	// to the pair's existing one (200).
	Created bool
}

// CreateOrAppendThread implements POST /threads: it adds text to the pair's
// conversation, starting that conversation if there isn't one yet.
func (r *Repository) CreateOrAppendThread(ctx context.Context, coachUserID, coacheeUserID uuid.UUID, text string) (CreateThreadResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return CreateThreadResult{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	id, created, err := r.addCoacheeMessage(ctx, tx, coachUserID, coacheeUserID, text)
	if err != nil {
		return CreateThreadResult{}, err
	}
	row, err := r.q.WithTx(tx).GetThreadWithNamesByID(ctx, id)
	if err != nil {
		return CreateThreadResult{}, fmt.Errorf("get thread: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return CreateThreadResult{}, fmt.Errorf("commit tx: %w", err)
	}
	return CreateThreadResult{Thread: fromGetThreadWithNamesByIDRow(row), Created: created}, nil
}

// AddCoacheeMessage is this package's entry point for other domains that need
// to reach a coach's inbox as part of their own write. It runs inside the
// caller's transaction, so the caller's row and the message commit together or
// not at all, while the thread rules stay here.
func (r *Repository) AddCoacheeMessage(ctx context.Context, tx pgx.Tx, coachUserID, coacheeUserID uuid.UUID, text string) error {
	_, _, err := r.addCoacheeMessage(ctx, tx, coachUserID, coacheeUserID, text)
	return err
}

// AddCoachMessage is AddCoacheeMessage for the coach's side. A coach never
// starts a conversation, so the pair must already have one.
func (r *Repository) AddCoachMessage(ctx context.Context, tx pgx.Tx, coachUserID, coacheeUserID uuid.UUID, text string) error {
	qtx := r.q.WithTx(tx)
	threadID, err := qtx.GetThreadIDByCoachAndCoachee(ctx, sqlcgen.GetThreadIDByCoachAndCoacheeParams{
		CoachUserID:   coachUserID,
		CoacheeUserID: coacheeUserID,
	})
	if err != nil {
		return fmt.Errorf("find thread: %w", err)
	}
	_, err = r.appendMessage(ctx, tx, threadID, true, TextBody(text), pgtype.UUID{})
	return err
}

// SendCoachMessage is AddCoachMessage for a transaction that begins with it. It
// locks both accounts before the conversation, like deleting one does, and
// refuses when one is gone.
func (r *Repository) SendCoachMessage(ctx context.Context, tx pgx.Tx, coachUserID, coacheeUserID uuid.UUID, text string) error {
	if err := refuseDeleted(ctx, r.q.WithTx(tx), coachUserID, coacheeUserID); err != nil {
		return err
	}
	return r.AddCoachMessage(ctx, tx, coachUserID, coacheeUserID, text)
}

// addCoacheeMessage finds or creates the pair's single thread and appends text
// to it. UNIQUE (coach_user_id, coachee_user_id) is what prevents a forked
// thread: a concurrent first message blocks on the insert until the other
// transaction commits, then falls through to appending.
func (r *Repository) addCoacheeMessage(ctx context.Context, tx pgx.Tx, coachUserID, coacheeUserID uuid.UUID, text string) (threadID uuid.UUID, created bool, err error) {
	if coachUserID == coacheeUserID {
		return uuid.UUID{}, false, apierror.Validation("you cannot contact yourself")
	}

	qtx := r.q.WithTx(tx)
	if err := refuseDeleted(ctx, qtx, coachUserID, coacheeUserID); err != nil {
		return uuid.UUID{}, false, err
	}

	threadID, err = qtx.InsertThreadIfNotExists(ctx, sqlcgen.InsertThreadIfNotExistsParams{
		CoachUserID:   coachUserID,
		CoacheeUserID: coacheeUserID,
	})
	created = err == nil
	if errors.Is(err, pgx.ErrNoRows) {
		threadID, err = qtx.GetThreadIDByCoachAndCoachee(ctx, sqlcgen.GetThreadIDByCoachAndCoacheeParams{
			CoachUserID:   coachUserID,
			CoacheeUserID: coacheeUserID,
		})
	}
	if err != nil {
		return uuid.UUID{}, false, fmt.Errorf("find or create thread: %w", err)
	}
	if created {
		// Rolling back removes the thread again. Checking here, not in the
		// handlers, covers every way to start a conversation, and leaves
		// existing ones open.
		accepting, err := qtx.CoachAcceptsNewThreads(ctx, coachUserID)
		if err != nil {
			return uuid.UUID{}, false, fmt.Errorf("coach accepts new threads: %w", err)
		}
		if !accepting {
			return uuid.UUID{}, false, errCoachNotAccepting
		}
	}

	if _, err := r.appendMessage(ctx, tx, threadID, false, TextBody(text), pgtype.UUID{}); err != nil {
		return uuid.UUID{}, false, err
	}
	return threadID, created, nil
}

// EraseUser removes the photos a user sent. Part of deleting an account. The
// messages stay, because the conversation is also the other person's.
func (r *Repository) EraseUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	if err := r.q.WithTx(tx).RemoveMessagePhotosOfUser(ctx, userID); err != nil {
		return fmt.Errorf("remove message photos: %w", err)
	}
	return nil
}
