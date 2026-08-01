package coach

// Score ports CoachRankingScorer.kt (shared/src/commonMain/kotlin/com/example/coach/core/model/CoachRankingScorer.kt)
// verbatim — same weights, same cold-start floor. It's a pure function of a
// Coach struct so it's testable without a DB and so the eventual "just move
// the same function" plan from that file's own doc comment stays true.
//
// boostMultiplier is reserved for a future paid-placement tier (guide §9) —
// no boost source exists yet, callers should pass 0.0. It's kept as a
// parameter (not hardcoded away) so that tier can be wired in later without
// changing this function's shape.
func Score(c Coach, boostMultiplier float64) float64 {
	const (
		wCompleteness   = 0.30
		wResponsiveness = 0.25
		wRating         = 0.30
		wVerification   = 0.15
	)
	return wCompleteness*completenessScore(c) +
		wResponsiveness*responsivenessScore(c) +
		wRating*ratingScore(c) +
		wVerification*verificationScore(c) +
		boostMultiplier
}

const (
	coldStartReviewFloor = 3
	coldStartRatingFloor = 3.5
)

// completenessScore is the fraction of {photoGallery non-empty, bio
// non-blank, packages non-empty, certifications non-empty, sessionDays
// non-empty} that hold true.
func completenessScore(c Coach) float64 {
	signals := [...]bool{
		len(c.PhotoGallery) > 0,
		!isBlank(c.Bio),
		len(c.Packages) > 0,
		len(c.Certifications) > 0,
		len(c.SessionDays) > 0,
	}
	count := 0
	for _, s := range signals {
		if s {
			count++
		}
	}
	return float64(count) / float64(len(signals))
}

func responsivenessScore(c Coach) float64 {
	if c.ResponsiveTier == ResponsiveTierResponsive {
		return 1.0
	}
	return 0.5
}

// ratingScore applies the cold-start floor: coaches with no rating yet, or
// too few reviews to trust the raw average, get a floor score instead of
// being buried behind review-heavy coaches.
func ratingScore(c Coach) float64 {
	if c.Rating == nil || c.RatingCount < coldStartReviewFloor {
		return coldStartRatingFloor / 5.0
	}
	return *c.Rating / 5.0
}

func verificationScore(c Coach) float64 {
	if c.VerificationStatus == VerificationVerified {
		return 1.0
	}
	return 0.0
}

func isBlank(s string) bool {
	for _, r := range s {
		if r != ' ' && r != '\t' && r != '\n' && r != '\r' {
			return false
		}
	}
	return true
}
