package coach

import "testing"

func ptr[T any](v T) *T { return &v }

func TestScore_ColdStartFloorAppliesBelowReviewThreshold(t *testing.T) {
	// A coach with only 2 reviews (below COLD_START_REVIEW_FLOOR = 3) uses
	// the 3.5/5.0 floor even though their raw rating (5.0) is higher.
	coldStart := Coach{
		Rating:      ptr(5.0),
		RatingCount: 2,
	}
	got := ratingScore(coldStart)
	want := coldStartRatingFloor / 5.0
	if got != want {
		t.Errorf("ratingScore() with ratingCount below floor = %v, want %v (cold-start floor)", got, want)
	}
}

func TestScore_ColdStartFloorAppliesWhenRatingNil(t *testing.T) {
	noRating := Coach{Rating: nil, RatingCount: 0}
	got := ratingScore(noRating)
	want := coldStartRatingFloor / 5.0
	if got != want {
		t.Errorf("ratingScore() with nil rating = %v, want %v", got, want)
	}
}

func TestScore_UsesRawRatingAboveFloor(t *testing.T) {
	established := Coach{Rating: ptr(4.0), RatingCount: 10}
	got := ratingScore(established)
	want := 4.0 / 5.0
	if got != want {
		t.Errorf("ratingScore() with ratingCount above floor = %v, want %v", got, want)
	}
}

func TestScore_ExactlyAtReviewFloorUsesRawRating(t *testing.T) {
	// COLD_START_REVIEW_FLOOR = 3 is the boundary: the Kotlin source checks
	// `ratingCount < COLD_START_REVIEW_FLOOR`, so exactly 3 reviews should
	// NOT hit the floor.
	atFloor := Coach{Rating: ptr(2.0), RatingCount: 3}
	got := ratingScore(atFloor)
	want := 2.0 / 5.0
	if got != want {
		t.Errorf("ratingScore() at exactly the review floor = %v, want %v (should use raw rating, not floor)", got, want)
	}
}

func TestCompletenessScore_Fraction(t *testing.T) {
	cases := []struct {
		name  string
		coach Coach
		want  float64
	}{
		{
			name:  "nothing set",
			coach: Coach{},
			want:  0.0,
		},
		{
			name: "everything set",
			coach: Coach{
				PhotoGallery:   []string{"img://1"},
				Bio:            "Ten years coaching chess.",
				Packages:       []SessionPackage{{Name: "Basic"}},
				Certifications: []Certification{{Name: "USCF Level 3"}},
				SessionDays:    []string{"MONDAY"},
			},
			want: 1.0,
		},
		{
			name: "only bio and packages",
			coach: Coach{
				Bio:      "Some bio",
				Packages: []SessionPackage{{Name: "Basic"}},
			},
			want: 2.0 / 5.0,
		},
		{
			name: "blank bio does not count",
			coach: Coach{
				Bio:            "   \t\n",
				PhotoGallery:   []string{"img://1"},
				Certifications: []Certification{{Name: "Cert"}},
			},
			want: 2.0 / 5.0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := completenessScore(tc.coach)
			if got != tc.want {
				t.Errorf("completenessScore() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestResponsivenessScore(t *testing.T) {
	if got := responsivenessScore(Coach{ResponsiveTier: ResponsiveTierResponsive}); got != 1.0 {
		t.Errorf("responsivenessScore(RESPONSIVE) = %v, want 1.0", got)
	}
	if got := responsivenessScore(Coach{ResponsiveTier: ResponsiveTierStandard}); got != 0.5 {
		t.Errorf("responsivenessScore(STANDARD) = %v, want 0.5", got)
	}
}

func TestVerificationScore(t *testing.T) {
	if got := verificationScore(Coach{VerificationStatus: VerificationVerified}); got != 1.0 {
		t.Errorf("verificationScore(VERIFIED) = %v, want 1.0", got)
	}
	if got := verificationScore(Coach{VerificationStatus: VerificationNone}); got != 0.0 {
		t.Errorf("verificationScore(NONE) = %v, want 0.0", got)
	}
	if got := verificationScore(Coach{VerificationStatus: VerificationPending}); got != 0.0 {
		t.Errorf("verificationScore(PENDING) = %v, want 0.0", got)
	}
}

func TestScore_FullyQualifiedCoachBeatsBareMinimumCoach(t *testing.T) {
	strong := Coach{
		PhotoGallery:       []string{"img://1"},
		Bio:                "Experienced coach.",
		Packages:           []SessionPackage{{Name: "Basic"}},
		Certifications:     []Certification{{Name: "Cert"}},
		SessionDays:        []string{"MONDAY"},
		Rating:             ptr(4.8),
		RatingCount:        50,
		ResponsiveTier:     ResponsiveTierResponsive,
		VerificationStatus: VerificationVerified,
	}
	weak := Coach{}

	strongScore := Score(strong, 0)
	weakScore := Score(weak, 0)
	if strongScore <= weakScore {
		t.Errorf("expected a fully-qualified coach (%v) to outscore a bare-minimum coach (%v)", strongScore, weakScore)
	}
}

func TestScore_BoostMultiplierIsAdditive(t *testing.T) {
	c := Coach{Rating: ptr(4.0), RatingCount: 10, ResponsiveTier: ResponsiveTierStandard}
	base := Score(c, 0)
	boosted := Score(c, 0.2)
	const epsilon = 1e-9
	if diff := (boosted - base) - 0.2; diff > epsilon || diff < -epsilon {
		t.Errorf("Score() with boostMultiplier=0.2 should add ~0.2 to the base score; base=%v boosted=%v diff=%v", base, boosted, boosted-base)
	}
}
