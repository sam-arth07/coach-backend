// Package interest owns the interests table — coachee-submitted leads
// against a coach's listing. See docs/backend-implementation-guide.md §3
// (InterestRequest) and §5.5 (Leads / InterestRepository).
package interest

import "coach-backend/internal/platform/db/sqlcgen"

// InterestRequest is the client-facing DTO — field names/types match the
// guide §3 model verbatim. Note createdAtEpochMs is epoch millis, not
// RFC3339, per the guide (unlike most other timestamps in this codebase).
type InterestRequest struct {
	ID               string `json:"id"`
	CoachID          string `json:"coachId"`
	ServiceName      string `json:"serviceName"`
	Message          string `json:"message"`
	ConsentGiven     bool   `json:"consentGiven"`
	CreatedAtEpochMs int64  `json:"createdAtEpochMs"`
}

func toInterestRequest(row sqlcgen.Interest) InterestRequest {
	return InterestRequest{
		ID:               row.ID.String(),
		CoachID:          row.CoachUserID.String(),
		ServiceName:      row.ServiceName,
		Message:          row.Message,
		ConsentGiven:     row.ConsentGiven,
		CreatedAtEpochMs: row.CreatedAt.Time.UnixMilli(),
	}
}
