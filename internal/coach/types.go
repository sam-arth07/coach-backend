// Package coach implements coach discovery (marketplace browse/search/rank)
// and the coach's own editable profile. It owns coach_profiles and every
// table FK'd to it (coach_categories, coaches_media, certifications,
// session_packages, session_days) — see CLAUDE.md's ownership-boundary
// section. It reads (never writes) reviews, interests, and
// responsiveness_stats, which belong to other domains.
//
// # A note on CoachProfile and delivery_mode/subcategory/location
//
// coach_profiles has subcategory, delivery_mode, and location columns (from
// PR1's schema, and required by the Coach marketplace read model + the
// "minimally complete profile" gate below), but the CoachProfile edit DTO
// specified by guide §3 — and the actual client Kotlin model,
// core/model/CoachProfile.kt — has no fields for any of the three. That
// means PUT /me/coach-profile, as specified, can never set delivery_mode,
// so a coach can never satisfy ListCoaches' completeness gate purely by
// calling this PR's API. This is flagged rather than silently patched by
// inventing extra JSON fields the client doesn't send (guide's own
// instruction: deviations get flagged, not silently absorbed). See the PR
// description for the full note; a follow-up either needs to add these
// fields to the client+guide's CoachProfile, or set them through some other
// channel (seed data, admin, onboarding-specific endpoint).
package coach

// Category is a static-ish lookup value coaches attach to their profile.
type Category struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// SessionPackage is a coach-defined pricing package.
type SessionPackage struct {
	Name         string  `json:"name"`
	HourlyPrice  int     `json:"hourlyPrice"`
	MonthlyPrice int     `json:"monthlyPrice"`
	Note         *string `json:"note"`
}

// Certification is a coach-claimed credential. ProofRef is reserved (guide
// §3: "currently unused by any UI") — no upload plumbing is built for it,
// it's just stored/returned opaquely if a client ever sends one.
type Certification struct {
	Name     string  `json:"name"`
	Issuer   string  `json:"issuer"`
	ProofRef *string `json:"proofRef"`
}

// Coach is the marketplace-facing read model — what a coachee browses. Only
// coaches with a minimally-complete profile (delivery_mode and
// price_per_session both set) are ever assembled into this shape; see
// Repository's completeness gate.
type Coach struct {
	ID                 string           `json:"id"`
	Name               string           `json:"name"`
	PhotoURL           *string          `json:"photoUrl"`
	PhotoGallery       []string         `json:"photoGallery"`
	CategoryIDs        []string         `json:"categoryIds"`
	Subcategory        *string          `json:"subcategory"`
	DeliveryMode       string           `json:"deliveryMode"`
	PricePerSession    int              `json:"pricePerSession"`
	ExperienceYears    int              `json:"experienceYears"`
	Bio                string           `json:"bio"`
	IsNew              bool             `json:"isNew"`
	Rating             *float64         `json:"rating"` // null = "not yet rated" — NEVER coalesce to 0, see guide §3
	RatingCount        int              `json:"ratingCount"`
	Location           string           `json:"location"`
	AudienceTypes      []string         `json:"audienceTypes"`
	BatchTypes         []string         `json:"batchTypes"`
	SessionDays        []string         `json:"sessionDays"`
	Packages           []SessionPackage `json:"packages"`
	InterestedCount    int              `json:"interestedCount"`
	Certifications     []Certification  `json:"certifications"`
	VerificationStatus string           `json:"verificationStatus"`
	ResponsiveTier     string           `json:"responsiveTier"`
}

// CoachProfile is the signed-in coach's own editable profile — edit-oriented
// shape, distinct from Coach (display-oriented), per guide §3. It has no id
// field: it's implicitly the caller from auth.UserFromContext.
type CoachProfile struct {
	Name               string           `json:"name"`
	PhotoRef           *string          `json:"photoRef"`
	GalleryRefs        []string         `json:"galleryRefs"`
	Bio                string           `json:"bio"`
	CategoryIDs        []string         `json:"categoryIds"`
	ExperienceYears    *int             `json:"experienceYears"`
	PricePerSession    *int             `json:"pricePerSession"`
	AvailabilitySet    bool             `json:"availabilitySet"`
	Packages           []SessionPackage `json:"packages"`
	SessionDays        []string         `json:"sessionDays"`
	AudienceTypes      []string         `json:"audienceTypes"`
	BatchTypes         []string         `json:"batchTypes"`
	Certifications     []Certification  `json:"certifications"`
	VerificationStatus string           `json:"verificationStatus"`
}

// Enum value sets, per guide §3. Validated on write (PUT /me/coach-profile);
// never silently accept an unknown value into these array columns.
var (
	validAudienceTypes = set("ADULTS", "KIDS")
	validBatchTypes    = set("ONE_ON_ONE", "GROUP", "ONLINE")
	validDaysOfWeek    = set("MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY")
)

const (
	VerificationNone     = "NONE"
	VerificationPending  = "PENDING"
	VerificationVerified = "VERIFIED"

	ResponsiveTierStandard   = "STANDARD"
	ResponsiveTierResponsive = "RESPONSIVE"
)

func set(values ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(values))
	for _, v := range values {
		m[v] = struct{}{}
	}
	return m
}

func validateEnumSlice(values []string, allowed map[string]struct{}, fieldName string) error {
	for _, v := range values {
		if _, ok := allowed[v]; !ok {
			return validationErrorf("%s contains invalid value %q", fieldName, v)
		}
	}
	return nil
}

// nonNilStrings guarantees a slice marshals as `[]`, never JSON `null` — the
// client's kotlinx.serialization types are non-nullable Lists, not List?.
func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nonNilPackages(s []SessionPackage) []SessionPackage {
	if s == nil {
		return []SessionPackage{}
	}
	return s
}

func nonNilCertifications(s []Certification) []Certification {
	if s == nil {
		return []Certification{}
	}
	return s
}
