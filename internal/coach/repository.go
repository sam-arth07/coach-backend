package coach

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/db/sqlcgen"
	"coach-backend/internal/platform/storage"
)

type Repository struct {
	q    *sqlcgen.Queries
	pool *pgxpool.Pool
	refs storage.Refs
}

func NewRepository(pool *pgxpool.Pool, refs storage.Refs) *Repository {
	return &Repository{q: sqlcgen.New(pool), pool: pool, refs: refs}
}

// coreFields is the shared scalar shape behind every discovery query
// (ListCoaches, ListFeaturedCoaches, ListCoachesForRanking, GetCoachByID,
// SearchCoaches) — each has its own sqlc-generated row type with identical
// columns, so these tiny adapters exist purely to normalize into one type
// before assembleCoaches attaches the batch-fetched child collections.
type coreFields struct {
	UserID             uuid.UUID
	Name               string
	PhotoRef           *string
	Bio                string
	Subcategory        *string
	DeliveryMode       *string
	PricePerSession    *int32
	ExperienceYears    *int32
	Location           *string
	AudienceTypes      []string
	BatchTypes         []string
	VerificationStatus string
	IsNew              bool
	InterestedCount    int32
	ResponsiveTier     string
	AcceptingRequests  bool
}

func coreFromListCoaches(r sqlcgen.ListCoachesRow) coreFields {
	return coreFields{
		UserID: r.UserID, Name: r.Name, PhotoRef: r.PhotoRef, Bio: r.Bio,
		Subcategory: r.Subcategory, DeliveryMode: r.DeliveryMode,
		PricePerSession: r.PricePerSession, ExperienceYears: r.ExperienceYears,
		Location: r.Location, AudienceTypes: r.AudienceTypes, BatchTypes: r.BatchTypes,
		VerificationStatus: r.VerificationStatus, IsNew: r.IsNew,
		InterestedCount: r.InterestedCount, ResponsiveTier: r.ResponsiveTier,
		AcceptingRequests: true,
	}
}

func coreFromListFeaturedCoaches(r sqlcgen.ListFeaturedCoachesRow) coreFields {
	return coreFields{
		UserID: r.UserID, Name: r.Name, PhotoRef: r.PhotoRef, Bio: r.Bio,
		Subcategory: r.Subcategory, DeliveryMode: r.DeliveryMode,
		PricePerSession: r.PricePerSession, ExperienceYears: r.ExperienceYears,
		Location: r.Location, AudienceTypes: r.AudienceTypes, BatchTypes: r.BatchTypes,
		VerificationStatus: r.VerificationStatus, IsNew: r.IsNew,
		InterestedCount: r.InterestedCount, ResponsiveTier: r.ResponsiveTier,
		AcceptingRequests: true,
	}
}

func coreFromListCoachesForRanking(r sqlcgen.ListCoachesForRankingRow) coreFields {
	return coreFields{
		UserID: r.UserID, Name: r.Name, PhotoRef: r.PhotoRef, Bio: r.Bio,
		Subcategory: r.Subcategory, DeliveryMode: r.DeliveryMode,
		PricePerSession: r.PricePerSession, ExperienceYears: r.ExperienceYears,
		Location: r.Location, AudienceTypes: r.AudienceTypes, BatchTypes: r.BatchTypes,
		VerificationStatus: r.VerificationStatus, IsNew: r.IsNew,
		InterestedCount: r.InterestedCount, ResponsiveTier: r.ResponsiveTier,
		AcceptingRequests: true,
	}
}

func coreFromGetCoachByID(r sqlcgen.GetCoachByIDRow) coreFields {
	return coreFields{
		UserID: r.UserID, Name: r.Name, PhotoRef: r.PhotoRef, Bio: r.Bio,
		Subcategory: r.Subcategory, DeliveryMode: r.DeliveryMode,
		PricePerSession: r.PricePerSession, ExperienceYears: r.ExperienceYears,
		Location: r.Location, AudienceTypes: r.AudienceTypes, BatchTypes: r.BatchTypes,
		VerificationStatus: r.VerificationStatus, IsNew: r.IsNew,
		InterestedCount: r.InterestedCount, ResponsiveTier: r.ResponsiveTier,
		AcceptingRequests: r.AvailabilitySet,
	}
}

func coreFromSearchCoaches(r sqlcgen.SearchCoachesRow) coreFields {
	return coreFields{
		UserID: r.UserID, Name: r.Name, PhotoRef: r.PhotoRef, Bio: r.Bio,
		Subcategory: r.Subcategory, DeliveryMode: r.DeliveryMode,
		PricePerSession: r.PricePerSession, ExperienceYears: r.ExperienceYears,
		Location: r.Location, AudienceTypes: r.AudienceTypes, BatchTypes: r.BatchTypes,
		VerificationStatus: r.VerificationStatus, IsNew: r.IsNew,
		InterestedCount: r.InterestedCount, ResponsiveTier: r.ResponsiveTier,
		AcceptingRequests: true,
	}
}

func (r *Repository) ListCategories(ctx context.Context) ([]Category, error) {
	rows, err := r.q.GetCategories(ctx)
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}
	out := make([]Category, 0, len(rows))
	for _, row := range rows {
		out = append(out, Category{ID: row.ID, Name: row.Name})
	}
	return out, nil
}

func (r *Repository) ListCoaches(ctx context.Context, categoryID *string, limit, offset int) ([]Coach, int, error) {
	rows, err := r.q.ListCoaches(ctx, sqlcgen.ListCoachesParams{
		CategoryID:  categoryID,
		LimitCount:  toInt32(limit),
		OffsetCount: toInt32(offset),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list coaches: %w", err)
	}
	total, err := r.q.CountCoaches(ctx, categoryID)
	if err != nil {
		return nil, 0, fmt.Errorf("count coaches: %w", err)
	}
	cores := make([]coreFields, len(rows))
	for i, row := range rows {
		cores[i] = coreFromListCoaches(row)
	}
	coaches, err := r.assembleCoaches(ctx, cores)
	if err != nil {
		return nil, 0, err
	}
	return coaches, int(total), nil
}

func (r *Repository) ListFeaturedCoaches(ctx context.Context) ([]Coach, error) {
	rows, err := r.q.ListFeaturedCoaches(ctx)
	if err != nil {
		return nil, fmt.Errorf("list featured coaches: %w", err)
	}
	cores := make([]coreFields, len(rows))
	for i, row := range rows {
		cores[i] = coreFromListFeaturedCoaches(row)
	}
	return r.assembleCoaches(ctx, cores)
}

// ListCoachesForRanking returns the full eligible set (no LIMIT/OFFSET) —
// the handler scores, sorts, and paginates in memory. See db/queries/coach.sql.
func (r *Repository) ListCoachesForRanking(ctx context.Context, categoryID *string) ([]Coach, error) {
	rows, err := r.q.ListCoachesForRanking(ctx, categoryID)
	if err != nil {
		return nil, fmt.Errorf("list coaches for ranking: %w", err)
	}
	cores := make([]coreFields, len(rows))
	for i, row := range rows {
		cores[i] = coreFromListCoachesForRanking(row)
	}
	return r.assembleCoaches(ctx, cores)
}

// GetCoachByID returns pgx.ErrNoRows (wrapped) both when the id doesn't
// exist at all and when it belongs to a coach whose profile isn't
// minimally-complete yet — from the marketplace's point of view those are
// the same "not found", see the query's completeness gate.
func (r *Repository) GetCoachByID(ctx context.Context, id uuid.UUID) (Coach, error) {
	row, err := r.q.GetCoachByID(ctx, id)
	if err != nil {
		return Coach{}, err
	}
	coaches, err := r.assembleCoaches(ctx, []coreFields{coreFromGetCoachByID(row)})
	if err != nil {
		return Coach{}, err
	}
	return coaches[0], nil
}

func (r *Repository) SearchCoaches(ctx context.Context, query string, limit, offset int) ([]Coach, int, error) {
	rows, err := r.q.SearchCoaches(ctx, sqlcgen.SearchCoachesParams{
		Query:       query,
		LimitCount:  toInt32(limit),
		OffsetCount: toInt32(offset),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("search coaches: %w", err)
	}
	total, err := r.q.CountSearchCoaches(ctx, query)
	if err != nil {
		return nil, 0, fmt.Errorf("count search coaches: %w", err)
	}
	cores := make([]coreFields, len(rows))
	for i, row := range rows {
		cores[i] = coreFromSearchCoaches(row)
	}
	coaches, err := r.assembleCoaches(ctx, cores)
	if err != nil {
		return nil, 0, err
	}
	return coaches, int(total), nil
}

// assembleCoaches batch-fetches every child collection (media, certs,
// packages, session days, categories, review ratings) for the given cores in
// a fixed small number of queries (not N+1 per coach), then zips them
// together in Go. Fine at this scale (~1000 users) per CLAUDE.md.
func (r *Repository) assembleCoaches(ctx context.Context, cores []coreFields) ([]Coach, error) {
	if len(cores) == 0 {
		return []Coach{}, nil
	}

	ids := make([]uuid.UUID, len(cores))
	for i, c := range cores {
		ids[i] = c.UserID
	}

	media, err := r.q.ListMediaByCoachIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list media: %w", err)
	}
	certs, err := r.q.ListCertificationsByCoachIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list certifications: %w", err)
	}
	packages, err := r.q.ListSessionPackagesByCoachIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list packages: %w", err)
	}
	days, err := r.q.ListSessionDaysByCoachIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list session days: %w", err)
	}
	cats, err := r.q.ListCategoryIDsByCoachIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list category ids: %w", err)
	}
	ratings, err := r.q.ListReviewRatingsByCoachIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list review ratings: %w", err)
	}
	sessions, err := r.q.CountSessionsByCoachIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("count sessions: %w", err)
	}

	mediaByCoach := map[uuid.UUID][]string{}
	for _, m := range media {
		if url, ok := r.refs.URL(m.MediaRef); ok {
			mediaByCoach[m.CoachUserID] = append(mediaByCoach[m.CoachUserID], url)
		}
	}
	certsByCoach := map[uuid.UUID][]Certification{}
	for _, c := range certs {
		certsByCoach[c.CoachUserID] = append(certsByCoach[c.CoachUserID], Certification{
			Name: c.Name, Issuer: c.Issuer, ProofRef: c.ProofRef,
		})
	}
	packagesByCoach := map[uuid.UUID][]SessionPackage{}
	for _, p := range packages {
		packagesByCoach[p.CoachUserID] = append(packagesByCoach[p.CoachUserID], SessionPackage{
			Name: p.Name, HourlyPrice: int(p.HourlyPrice), MonthlyPrice: int(p.MonthlyPrice), Note: p.Note,
		})
	}
	daysByCoach := map[uuid.UUID][]string{}
	for _, d := range days {
		daysByCoach[d.CoachUserID] = append(daysByCoach[d.CoachUserID], d.DayOfWeek)
	}
	catsByCoach := map[uuid.UUID][]string{}
	for _, cc := range cats {
		catsByCoach[cc.CoachUserID] = append(catsByCoach[cc.CoachUserID], cc.CategoryID)
	}
	ratingSumByCoach := map[uuid.UUID]int{}
	ratingCountByCoach := map[uuid.UUID]int{}
	for _, rr := range ratings {
		ratingSumByCoach[rr.CoachUserID] += int(rr.Rating)
		ratingCountByCoach[rr.CoachUserID]++
	}

	sessionsByCoach := map[uuid.UUID]sqlcgen.CountSessionsByCoachIDsRow{}
	for _, s := range sessions {
		sessionsByCoach[s.CoachUserID] = s
	}

	out := make([]Coach, 0, len(cores))
	for _, core := range cores {
		var rating *float64
		count := ratingCountByCoach[core.UserID]
		if count > 0 {
			avg := float64(ratingSumByCoach[core.UserID]) / float64(count)
			rating = &avg
		}
		out = append(out, Coach{
			ID:                 core.UserID.String(),
			Name:               core.Name,
			PhotoURL:           r.refs.OptionalURL(core.PhotoRef),
			PhotoGallery:       nonNilStrings(mediaByCoach[core.UserID]),
			CategoryIDs:        nonNilStrings(catsByCoach[core.UserID]),
			Subcategory:        core.Subcategory,
			DeliveryMode:       derefString(core.DeliveryMode),
			PricePerSession:    int(derefInt32(core.PricePerSession)),
			ExperienceYears:    int(derefInt32(core.ExperienceYears)),
			Bio:                core.Bio,
			IsNew:              core.IsNew,
			Rating:             rating,
			RatingCount:        count,
			Location:           derefString(core.Location),
			AudienceTypes:      nonNilStrings(core.AudienceTypes),
			BatchTypes:         nonNilStrings(core.BatchTypes),
			SessionDays:        nonNilStrings(daysByCoach[core.UserID]),
			Packages:           nonNilPackages(packagesByCoach[core.UserID]),
			InterestedCount:    int(core.InterestedCount),
			Certifications:     nonNilCertifications(certsByCoach[core.UserID]),
			VerificationStatus: core.VerificationStatus,
			ResponsiveTier:     core.ResponsiveTier,
			AcceptingRequests:  core.AcceptingRequests,
			SessionsDone:       int(sessionsByCoach[core.UserID].Sessions),
			PeopleCoached:      int(sessionsByCoach[core.UserID].People),
		})
	}
	return out, nil
}

// GetCoachProfile returns (profile, exists, error). exists=false (with a nil
// error) means no coach_profiles row yet — the handler's job to turn that
// into a zero-value 200, not this layer's (see guide: "template on first
// access, not a 404").
func (r *Repository) GetCoachProfile(ctx context.Context, userID uuid.UUID) (CoachProfile, bool, error) {
	row, err := r.q.GetCoachProfileByUserID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return CoachProfile{}, false, nil
	}
	if err != nil {
		return CoachProfile{}, false, fmt.Errorf("get coach profile: %w", err)
	}

	ids := []uuid.UUID{row.UserID}
	media, err := r.q.ListMediaByCoachIDs(ctx, ids)
	if err != nil {
		return CoachProfile{}, false, fmt.Errorf("list media: %w", err)
	}
	certs, err := r.q.ListCertificationsByCoachIDs(ctx, ids)
	if err != nil {
		return CoachProfile{}, false, fmt.Errorf("list certifications: %w", err)
	}
	packages, err := r.q.ListSessionPackagesByCoachIDs(ctx, ids)
	if err != nil {
		return CoachProfile{}, false, fmt.Errorf("list packages: %w", err)
	}
	days, err := r.q.ListSessionDaysByCoachIDs(ctx, ids)
	if err != nil {
		return CoachProfile{}, false, fmt.Errorf("list session days: %w", err)
	}
	cats, err := r.q.ListCategoryIDsByCoachIDs(ctx, ids)
	if err != nil {
		return CoachProfile{}, false, fmt.Errorf("list category ids: %w", err)
	}

	galleryRefs := make([]string, 0, len(media))
	for _, m := range media {
		if url, ok := r.refs.URL(m.MediaRef); ok {
			galleryRefs = append(galleryRefs, url)
		}
	}
	certifications := make([]Certification, 0, len(certs))
	for _, c := range certs {
		certifications = append(certifications, Certification{Name: c.Name, Issuer: c.Issuer, ProofRef: c.ProofRef})
	}
	pkgs := make([]SessionPackage, 0, len(packages))
	for _, p := range packages {
		pkgs = append(pkgs, SessionPackage{Name: p.Name, HourlyPrice: int(p.HourlyPrice), MonthlyPrice: int(p.MonthlyPrice), Note: p.Note})
	}
	sessionDays := make([]string, 0, len(days))
	for _, d := range days {
		sessionDays = append(sessionDays, d.DayOfWeek)
	}
	categoryIDs := make([]string, 0, len(cats))
	for _, c := range cats {
		categoryIDs = append(categoryIDs, c.CategoryID)
	}

	return CoachProfile{
		Name:               row.Name,
		PhotoRef:           r.refs.OptionalURL(row.PhotoRef),
		GalleryRefs:        galleryRefs,
		Bio:                row.Bio,
		CategoryIDs:        categoryIDs,
		Subcategory:        row.Subcategory,
		DeliveryMode:       row.DeliveryMode,
		Location:           derefString(row.Location),
		ExperienceYears:    int32PtrToIntPtr(row.ExperienceYears),
		PricePerSession:    int32PtrToIntPtr(row.PricePerSession),
		AvailabilitySet:    row.AvailabilitySet,
		Packages:           pkgs,
		SessionDays:        sessionDays,
		AudienceTypes:      nonNilStrings(row.AudienceTypes),
		BatchTypes:         nonNilStrings(row.BatchTypes),
		Certifications:     certifications,
		VerificationStatus: row.VerificationStatus,
	}, true, nil
}

// UpsertCoachProfile writes coach_profiles plus every child table in one
// transaction: replace-all-on-update (delete then reinsert) rather than
// diffing, per CLAUDE.md's stated convention at this scale. Returns a
// validation error for a photo the coach didn't upload.
func (r *Repository) UpsertCoachProfile(ctx context.Context, userID uuid.UUID, profile coachProfileUpdate) error {
	photoKey, err := r.refs.ClaimOptional(userID, profile.PhotoRef)
	if err != nil {
		return err
	}
	galleryKeys := make([]string, len(profile.GalleryRefs))
	for i, ref := range profile.GalleryRefs {
		if galleryKeys[i], err = r.refs.Claim(userID, ref); err != nil {
			return err
		}
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) // no-op once committed

	qtx := r.q.WithTx(tx)

	priceParam := intPtrToInt32Ptr(profile.PricePerSession)
	expParam := intPtrToInt32Ptr(profile.ExperienceYears)

	if _, err := qtx.UpsertCoachProfile(ctx, sqlcgen.UpsertCoachProfileParams{
		UserID:          userID,
		Name:            profile.Name,
		PhotoRef:        photoKey,
		Bio:             profile.Bio,
		Subcategory:     trimToNil(derefString(profile.Subcategory.Value)),
		DeliveryMode:    trimToNil(derefString(profile.DeliveryMode.Value)),
		Location:        trimToNil(derefString(profile.Location.Value)),
		SetSubcategory:  profile.Subcategory.Sent,
		SetDeliveryMode: profile.DeliveryMode.Sent,
		SetLocation:     profile.Location.Sent,
		PricePerSession: priceParam,
		ExperienceYears: expParam,
		AvailabilitySet: profile.AvailabilitySet,
		AudienceTypes:   nonNilStrings(profile.AudienceTypes),
		BatchTypes:      nonNilStrings(profile.BatchTypes),
	}); err != nil {
		return fmt.Errorf("upsert coach profile: %w", err)
	}

	if err := qtx.DeleteCoachCategories(ctx, userID); err != nil {
		return fmt.Errorf("delete categories: %w", err)
	}
	for _, catID := range profile.CategoryIDs {
		if err := qtx.InsertCoachCategory(ctx, sqlcgen.InsertCoachCategoryParams{CoachUserID: userID, CategoryID: catID}); err != nil {
			return fmt.Errorf("insert category %q: %w", catID, err)
		}
	}

	if err := qtx.DeleteCoachMedia(ctx, userID); err != nil {
		return fmt.Errorf("delete media: %w", err)
	}
	for i, key := range galleryKeys {
		if err := qtx.InsertCoachMedia(ctx, sqlcgen.InsertCoachMediaParams{
			CoachUserID: userID, MediaRef: key, Position: int32(i),
		}); err != nil {
			return fmt.Errorf("insert media: %w", err)
		}
	}

	if err := qtx.DeleteCertifications(ctx, userID); err != nil {
		return fmt.Errorf("delete certifications: %w", err)
	}
	for _, c := range profile.Certifications {
		if err := qtx.InsertCertification(ctx, sqlcgen.InsertCertificationParams{
			CoachUserID: userID, Name: c.Name, Issuer: c.Issuer, ProofRef: c.ProofRef,
		}); err != nil {
			return fmt.Errorf("insert certification: %w", err)
		}
	}

	if err := qtx.DeleteSessionPackages(ctx, userID); err != nil {
		return fmt.Errorf("delete packages: %w", err)
	}
	for _, p := range profile.Packages {
		if err := qtx.InsertSessionPackage(ctx, sqlcgen.InsertSessionPackageParams{
			CoachUserID: userID, Name: p.Name, HourlyPrice: toInt32(p.HourlyPrice),
			MonthlyPrice: toInt32(p.MonthlyPrice), Note: p.Note,
		}); err != nil {
			return fmt.Errorf("insert package: %w", err)
		}
	}

	// Once a coach has booking hours, their days come from those, whatever the
	// app still had from before.
	days, err := qtx.ListBookableDays(ctx, userID)
	if err != nil {
		return fmt.Errorf("list bookable days: %w", err)
	}
	if len(days) == 0 {
		days = profile.SessionDays
	}
	if err := r.ReplaceSessionDays(ctx, tx, userID, days); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// ReplaceSessionDays sets the weekdays shown on a coach's profile, inside the
// caller's transaction. internal/booking calls it too, so that the days a coach
// can be booked on are the days people see.
func (r *Repository) ReplaceSessionDays(ctx context.Context, tx pgx.Tx, userID uuid.UUID, days []string) error {
	qtx := r.q.WithTx(tx)
	if err := qtx.DeleteSessionDays(ctx, userID); err != nil {
		return fmt.Errorf("delete session days: %w", err)
	}
	for _, d := range days {
		if err := qtx.InsertSessionDay(ctx, sqlcgen.InsertSessionDayParams{CoachUserID: userID, DayOfWeek: d}); err != nil {
			return fmt.Errorf("insert session day: %w", err)
		}
	}
	return nil
}

// trimToNil stores blank optional text as NULL, so "not set" has exactly one
// representation in the database.
func trimToNil(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func derefInt32(p *int32) int32 {
	if p == nil {
		return 0
	}
	return *p
}

func int32PtrToIntPtr(p *int32) *int {
	if p == nil {
		return nil
	}
	v := int(*p)
	return &v
}

func intPtrToInt32Ptr(p *int) *int32 {
	if p == nil {
		return nil
	}
	v := toInt32(*p)
	return &v
}

// StartProfile gives someone who takes this role as their second one the name and
// photo of their other profile, so they aren't asked again. It leaves a profile
// that exists alone.
func (r *Repository) StartProfile(ctx context.Context, userID uuid.UUID) error {
	if err := r.q.StartCoachProfile(ctx, userID); err != nil {
		return fmt.Errorf("start coach profile: %w", err)
	}
	return nil
}

// EraseUser empties the coach profile, which also takes it out of every list,
// and forgets which coaches the person saved.
// Part of deleting an account.
func (r *Repository) EraseUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	q := r.q.WithTx(tx)
	for _, erase := range []func(context.Context, uuid.UUID) error{
		q.EraseCoachProfile, q.DeleteCoachCategories, q.DeleteCoachMedia,
		q.DeleteCertifications, q.DeleteSessionPackages, q.DeleteSessionDays,
		q.DeleteSavedCoachesOf,
	} {
		if err := erase(ctx, userID); err != nil {
			return fmt.Errorf("erase coach profile: %w", err)
		}
	}
	return nil
}
