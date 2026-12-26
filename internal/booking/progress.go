package booking

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"coach-backend/internal/platform/db/sqlcgen"
)

// Progress adds up someone's sessions that took place, on one side of them.
func (r *Repository) Progress(ctx context.Context, userID uuid.UUID, asCoach bool, timeZone string) (Progress, error) {
	p, err := r.q.GetProgress(ctx, sqlcgen.GetProgressParams{UserID: userID, AsCoach: asCoach, TimeZone: timeZone})
	if err != nil {
		return Progress{}, fmt.Errorf("get progress: %w", err)
	}
	return Progress{
		Sessions: p.Sessions, Minutes: p.Minutes, People: p.People,
		WeeksInARow: p.WeeksInARow, HadSessionThisWeek: p.HadSessionThisWeek,
	}, nil
}
