// Package coach implements coach discovery (marketplace browse/search/rank)
// and the coach's own editable profile. It owns coach_profiles and every
// table FK'd to it (coach_categories, coaches_media, certifications,
// session_packages, session_days) — see CLAUDE.md's ownership-boundary
// section. It reads (never writes) reviews, interests, and
// responsiveness_stats, which belong to other domains.
package coach

import "encoding/json"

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
	// AcceptingRequests is false for a coach who paused new coachees. Lists
	// leave such coaches out, so only GET /coaches/{id} can return false.
	AcceptingRequests bool `json:"acceptingRequests"`
	// SessionsDone counts the sessions booked in the app that took place, and
	// PeopleCoached the different people they were with.
	SessionsDone  int `json:"sessionsDone"`
	PeopleCoached int `json:"peopleCoached"`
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
	Subcategory        *string          `json:"subcategory"`
	DeliveryMode       *string          `json:"deliveryMode"` // null until chosen; required (with pricePerSession) to be listed
	Location           string           `json:"location"`     // "" when unset, never null: the client type is non-nullable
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

// coachProfileUpdate is the PUT /me/coach-profile body. For the fields it
// redeclares, "left out" and "sent empty" differ: left out keeps the stored
// value, empty (null or "") clears it. See UpsertCoachProfile in
// db/queries/coach.sql.
type coachProfileUpdate struct {
	CoachProfile
	Subcategory  optionalString `json:"subcategory"`
	DeliveryMode optionalString `json:"deliveryMode"`
	Location     optionalString `json:"location"`
}

// optionalString records whether a JSON key was present at all.
// encoding/json calls UnmarshalJSON only for present keys, null included.
type optionalString struct {
	Sent  bool
	Value *string
}

func (o *optionalString) UnmarshalJSON(data []byte) error {
	o.Sent = true
	return json.Unmarshal(data, &o.Value)
}

// Enum value sets, per guide §3. Validated on write (PUT /me/coach-profile);
// never silently accept an unknown value into these array columns.
var (
	validDeliveryModes = set("REMOTE", "IN_PERSON", "BOTH")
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
