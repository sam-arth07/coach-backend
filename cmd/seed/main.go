// Command seed inserts sample data matching what the client's old mock
// repositories used to ship with (see Coach/shared/.../MockCoachRepository.kt
// and MockQueriesRepository.kt), so the app has something realistic to browse
// against a real backend. Local/preprod only — never run against prod.
//
// Raw SQL via pgx, deliberately outside the sqlc-typed query layer: this is a
// one-off script, not part of the API's request path.
//
// Idempotent: checks for the first seed coach's clerk_user_id before doing
// anything, so re-running is a safe no-op once seeded.
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type category struct{ id, name string }

type sessionPackage struct {
	name                      string
	hourlyPrice, monthlyPrice int
	note                      string
}

type certification struct{ name, issuer string }

type seedCoach struct {
	slug            string // used to build a stable fake clerk_user_id/phone
	name            string
	categoryIDs     []string
	subcategory     string
	deliveryMode    string
	pricePerSession int
	experienceYears int
	bio             string
	location        string
	audienceTypes   []string
	batchTypes      []string
	sessionDays     []string
	packages        []sessionPackage
	certifications  []certification
	verification    string
	isFeatured      bool
	// sampleRatings, if non-empty, seeds one review per value so the rating
	// aggregate query has something real to average — not an attempt to
	// reproduce the mock's exact ratingCount, just enough to exercise the
	// null-vs-computed-rating code path both ways.
	sampleRatings []int
	interestCount int
}

var categories = []category{
	{"music", "Music"}, {"fitness", "Fitness"}, {"dance", "Dance"},
	{"art", "Art"}, {"coding", "Coding"}, {"languages", "Languages"}, {"chess", "Chess"},
}

var weekdays = []string{"MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY"}

var coaches = []seedCoach{
	{
		slug: "c1", name: "Aarav Mehta", categoryIDs: []string{"music"}, subcategory: "Guitar",
		deliveryMode: "BOTH", pricePerSession: 800, experienceYears: 7,
		bio:           "Session guitarist turned teacher. I focus on getting you playing songs you love from lesson one, then layering in theory as you need it.",
		location:      "Sector 57, Gurugram",
		audienceTypes: []string{"ADULTS", "KIDS"}, batchTypes: []string{"ONE_ON_ONE", "ONLINE"},
		sessionDays: append(append([]string{}, weekdays...), "SATURDAY"),
		packages: []sessionPackage{
			{"Guitar for beginners", 800, 9000, "Minimum 12 classes a month recommended for steady progress."},
			{"Songwriting intensive", 1200, 13500, ""},
		},
		verification: "NONE", isFeatured: true, sampleRatings: []int{5, 5, 4, 5}, interestCount: 6,
	},
	{
		slug: "c2", name: "Priya Sharma", categoryIDs: []string{"music"}, subcategory: "Hindustani vocals",
		deliveryMode: "IN_PERSON", pricePerSession: 1000, experienceYears: 12,
		bio:           "Trained under Pandit Rajan Mishra. I teach khayal and light classical for beginners through advanced students.",
		location:      "Sector 45, Gurugram",
		audienceTypes: []string{"ADULTS"}, batchTypes: []string{"ONE_ON_ONE", "GROUP"},
		sessionDays: []string{"MONDAY", "WEDNESDAY", "FRIDAY"},
		packages: []sessionPackage{
			{"Classical foundation", 1000, 11000, "Riyaz discipline expected between sessions."},
		},
		verification: "VERIFIED", sampleRatings: []int{5, 5, 5}, interestCount: 3,
	},
	{
		slug: "c3", name: "Rohan Iyer", categoryIDs: []string{"fitness"}, subcategory: "Strength training",
		deliveryMode: "IN_PERSON", pricePerSession: 600, experienceYears: 5,
		bio:           "NSCA-certified trainer. Programs built around your schedule and equipment — home, gym, or park.",
		location:      "Sector 57, Gurugram",
		audienceTypes: []string{"ADULTS"}, batchTypes: []string{"ONE_ON_ONE", "GROUP"},
		sessionDays:    weekdays,
		certifications: []certification{{"NSCA-CPT", "NSCA"}},
		verification:   "NONE", interestCount: 2, // no sampleRatings: exercises the null-rating path
	},
	{
		slug: "c4", name: "Ananya Rao", categoryIDs: []string{"fitness"}, subcategory: "Yoga",
		deliveryMode: "BOTH", pricePerSession: 500, experienceYears: 9,
		bio:           "RYT-500 yoga teacher. Hatha and vinyasa with a strong focus on breath work and mobility.",
		location:      "Sector 50, Gurugram",
		audienceTypes: []string{"ADULTS", "KIDS"}, batchTypes: []string{"ONE_ON_ONE", "GROUP", "ONLINE"},
		sessionDays: append(append([]string{}, weekdays...), "SUNDAY"),
		packages: []sessionPackage{
			{"Yoga for kids & youth", 199, 5000, "Minimum 30 classes for visible flexibility gains."},
			{"Therapeutic yoga 1-on-1", 500, 12000, ""},
		},
		certifications: []certification{{"RYT-500", "Yoga Alliance"}},
		verification:   "VERIFIED", isFeatured: true, sampleRatings: []int{5, 4, 5, 5, 4}, interestCount: 6,
	},
	{
		slug: "c5", name: "Vikram Nair", categoryIDs: []string{"fitness"}, subcategory: "Running",
		deliveryMode: "IN_PERSON", pricePerSession: 450, experienceYears: 4,
		bio:           "Marathon coach. Couch-to-5k through sub-4 marathon plans, with weekly track sessions.",
		location:      "Sector 29, Gurugram",
		audienceTypes: []string{"ADULTS"}, batchTypes: []string{"GROUP"},
		sessionDays:  []string{"SATURDAY", "SUNDAY"},
		verification: "NONE", sampleRatings: []int{1}, interestCount: 0,
	},
	{
		slug: "c6", name: "Meera Krishnan", categoryIDs: []string{"dance"}, subcategory: "Bharatanatyam",
		deliveryMode: "IN_PERSON", pricePerSession: 700, experienceYears: 15,
		bio:           "Performing artist with 15 years of stage experience. Structured arangetram preparation available.",
		location:      "DLF Phase 3, Gurugram",
		audienceTypes: []string{"KIDS", "ADULTS"}, batchTypes: []string{"GROUP", "ONE_ON_ONE"},
		sessionDays: []string{"TUESDAY", "THURSDAY", "SATURDAY"},
		packages: []sessionPackage{
			{"Arangetram preparation", 700, 8000, "Two-year committed track; stage costs separate."},
		},
		verification: "NONE", sampleRatings: []int{5, 5, 4}, interestCount: 4,
	},
	{
		slug: "c7", name: "Kabir Singh", categoryIDs: []string{"dance", "fitness"}, subcategory: "Hip hop",
		deliveryMode: "BOTH", pricePerSession: 550, experienceYears: 6,
		bio:           "Battle dancer and choreographer. Classes double as a serious cardio workout.",
		location:      "Sector 14, Gurugram",
		audienceTypes: []string{"KIDS", "ADULTS"}, batchTypes: []string{"GROUP", "ONLINE"},
		sessionDays:  weekdays,
		verification: "NONE", interestCount: 1,
	},
	{
		slug: "c8", name: "Sneha Patil", categoryIDs: []string{"coding"}, subcategory: "Android development",
		deliveryMode: "REMOTE", pricePerSession: 1200, experienceYears: 8,
		bio:           "Senior Android engineer. Kotlin, Compose, and interview prep — project-based learning, no slide decks.",
		location:      "Online",
		audienceTypes: []string{"ADULTS"}, batchTypes: []string{"ONE_ON_ONE", "ONLINE"},
		sessionDays: []string{"MONDAY", "WEDNESDAY", "SATURDAY"},
		packages: []sessionPackage{
			{"Compose bootcamp", 1200, 14000, "Ship a portfolio app in 8 weeks."},
			{"Interview prep sprint", 1500, 16000, ""},
		},
		certifications: []certification{{"Associate Android Developer", "Google"}, {"Kotlin Certified Developer", "JetBrains"}},
		verification:   "VERIFIED", isFeatured: true, sampleRatings: []int{5, 5, 4, 5}, interestCount: 8,
	},
	{
		slug: "c9", name: "Arjun Desai", categoryIDs: []string{"coding"}, subcategory: "Python & data",
		deliveryMode: "REMOTE", pricePerSession: 900, experienceYears: 6,
		bio:           "Data engineer by day. I teach Python from scratch through pandas and building your first ML model.",
		location:      "Online",
		audienceTypes: []string{"ADULTS", "KIDS"}, batchTypes: []string{"ONLINE", "GROUP"},
		sessionDays:  []string{"TUESDAY", "THURSDAY"},
		verification: "NONE", interestCount: 0,
	},
	{
		slug: "c10", name: "Elena D'Souza", categoryIDs: []string{"languages"}, subcategory: "Spanish",
		deliveryMode: "REMOTE", pricePerSession: 650, experienceYears: 10,
		bio:           "DELE-certified instructor. Conversational Spanish from day one — grammar comes along for the ride.",
		location:      "Online",
		audienceTypes: []string{"ADULTS"}, batchTypes: []string{"ONE_ON_ONE", "ONLINE"},
		sessionDays: weekdays,
		packages: []sessionPackage{
			{"Conversational Spanish", 650, 7500, "A2 in ~4 months at 3 sessions a week."},
		},
		certifications: []certification{{"DELE", "Instituto Cervantes"}},
		verification:   "NONE", sampleRatings: []int{4, 5, 4, 4}, interestCount: 5,
	},
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}

	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer conn.Close(ctx)

	var alreadySeeded bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE clerk_user_id = 'seed_clerk_c1')`).Scan(&alreadySeeded); err != nil {
		return fmt.Errorf("check existing seed: %w", err)
	}
	if alreadySeeded {
		log.Println("already seeded (seed_clerk_c1 exists) — nothing to do")
		return nil
	}

	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	for _, c := range categories {
		if _, err := tx.Exec(ctx, `INSERT INTO categories (id, name) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING`, c.id, c.name); err != nil {
			return fmt.Errorf("insert category %s: %w", c.id, err)
		}
	}

	coachIDs := make(map[string]uuid.UUID, len(coaches))
	for i, c := range coaches {
		userID, err := seedUser(ctx, tx, "seed_clerk_"+c.slug, fmt.Sprintf("+9199900%05d", i+1), "COACH")
		if err != nil {
			return fmt.Errorf("seed user for %s: %w", c.slug, err)
		}
		coachIDs[c.slug] = userID

		if _, err := tx.Exec(ctx, `
			INSERT INTO coach_profiles (user_id, name, bio, subcategory, delivery_mode, price_per_session,
				experience_years, location, availability_set, audience_types, batch_types,
				verification_status, is_featured)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,true,$9,$10,$11,$12)`,
			userID, c.name, c.bio, c.subcategory, c.deliveryMode, c.pricePerSession,
			c.experienceYears, c.location, c.audienceTypes, c.batchTypes, c.verification, c.isFeatured,
		); err != nil {
			return fmt.Errorf("insert coach_profiles for %s: %w", c.slug, err)
		}

		for _, catID := range c.categoryIDs {
			if _, err := tx.Exec(ctx, `INSERT INTO coach_categories (coach_user_id, category_id) VALUES ($1,$2)`, userID, catID); err != nil {
				return fmt.Errorf("insert coach_categories for %s: %w", c.slug, err)
			}
		}
		for _, day := range c.sessionDays {
			if _, err := tx.Exec(ctx, `INSERT INTO session_days (coach_user_id, day_of_week) VALUES ($1,$2)`, userID, day); err != nil {
				return fmt.Errorf("insert session_days for %s: %w", c.slug, err)
			}
		}
		for _, p := range c.packages {
			if _, err := tx.Exec(ctx, `INSERT INTO session_packages (coach_user_id, name, hourly_price, monthly_price, note) VALUES ($1,$2,$3,$4,NULLIF($5,''))`,
				userID, p.name, p.hourlyPrice, p.monthlyPrice, p.note); err != nil {
				return fmt.Errorf("insert session_packages for %s: %w", c.slug, err)
			}
		}
		for _, cert := range c.certifications {
			if _, err := tx.Exec(ctx, `INSERT INTO certifications (coach_user_id, name, issuer) VALUES ($1,$2,$3)`, userID, cert.name, cert.issuer); err != nil {
				return fmt.Errorf("insert certifications for %s: %w", c.slug, err)
			}
		}
		for _, rating := range c.sampleRatings {
			if _, err := tx.Exec(ctx, `INSERT INTO reviews (coach_user_id, coachee_name, rating, comment) VALUES ($1,'Seed reviewer',$2,'Seed data review.')`, userID, rating); err != nil {
				return fmt.Errorf("insert review for %s: %w", c.slug, err)
			}
		}
		for n := 0; n < c.interestCount; n++ {
			if _, err := tx.Exec(ctx, `INSERT INTO interests (coach_user_id, service_name, message, consent_given) VALUES ($1,$2,'Seed data interest.',true)`,
				userID, c.subcategory); err != nil {
				return fmt.Errorf("insert interest for %s: %w", c.slug, err)
			}
		}
	}

	// Two demo coachees: "You" (mirrors the mock's SELF_COACHEE_NAME) and a
	// second identity so the c2 thread below has a distinct participant.
	youID, err := seedUser(ctx, tx, "seed_clerk_coachee_you", "+919990000000", "COACHEE")
	if err != nil {
		return fmt.Errorf("seed coachee 'You': %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO coachee_profiles (user_id, name, location) VALUES ($1,'You','Gurugram')`, youID); err != nil {
		return fmt.Errorf("insert coachee_profiles for You: %w", err)
	}

	suchitraID, err := seedUser(ctx, tx, "seed_clerk_coachee_suchitra", "+919990000001", "COACHEE")
	if err != nil {
		return fmt.Errorf("seed coachee Suchitra: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO coachee_profiles (user_id, name, location) VALUES ($1,'Suchitra Prusti','Gurugram')`, suchitraID); err != nil {
		return fmt.Errorf("insert coachee_profiles for Suchitra: %w", err)
	}

	// Three threads matching MockQueriesRepository.kt's shape. The mock's t3
	// used a placeholder coachId ("self") that doesn't correspond to a real
	// coach in a real system — substituted with c2 here.
	if err := seedThread(ctx, tx, coachIDs["c1"], youID,
		"Hi! I want to start guitar from scratch. Do you take complete beginners?",
		"Absolutely — most of my students start from zero. First session is a free trial."); err != nil {
		return fmt.Errorf("seed thread t1: %w", err)
	}
	if err := seedThread(ctx, tx, coachIDs["c4"], youID,
		"Is your yoga batch suitable for someone with lower-back issues?", ""); err != nil {
		return fmt.Errorf("seed thread t2: %w", err)
	}
	if err := seedThread(ctx, tx, coachIDs["c2"], suchitraID,
		"I am interested in your services. Can you please share more details about it?", ""); err != nil {
		return fmt.Errorf("seed thread t3: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	log.Printf("seeded %d categories, %d coaches, 2 coachees, 3 threads", len(categories), len(coaches))
	return nil
}

// seedUser inserts a fake identity (no real Clerk account behind it — local/
// preprod seed data only) and grants the given role. Returns the new user's
// internal id.
func seedUser(ctx context.Context, tx pgx.Tx, clerkUserID, phoneNumber, role string) (uuid.UUID, error) {
	var userID uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO users (clerk_user_id, phone_number) VALUES ($1,$2) RETURNING id`, clerkUserID, phoneNumber).Scan(&userID); err != nil {
		return uuid.UUID{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO user_roles (user_id, role) VALUES ($1,$2)`, userID, role); err != nil {
		return uuid.UUID{}, err
	}
	return userID, nil
}

// seedThread creates a thread with a first (coachee) message and, optionally,
// a coach reply — mirroring the two-message t1 thread and the single-message
// t2/t3 threads in the mock. unread_by_coach/unread_by_coachee follow the
// same rule as the real SendMessage flow (internal/messaging): whoever sends
// a message, their own side goes read, the other side goes unread — so the
// thread's final unread state is just "who sent the last message."
func seedThread(ctx context.Context, tx pgx.Tx, coachID, coacheeID uuid.UUID, firstMsg, reply string) error {
	unreadByCoach, unreadByCoachee := true, false // after the coachee's first message
	preview := firstMsg
	if reply != "" {
		unreadByCoach, unreadByCoachee = false, true // after the coach's reply
		preview = reply
	}

	var threadID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO threads (coach_user_id, coachee_user_id, last_message_preview, unread_by_coach, unread_by_coachee)
		VALUES ($1,$2,$3,$4,$5) RETURNING id`,
		coachID, coacheeID, preview, unreadByCoach, unreadByCoachee,
	).Scan(&threadID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO messages (thread_id, sender_is_coach, text) VALUES ($1,false,$2)`, threadID, firstMsg); err != nil {
		return err
	}
	if reply != "" {
		if _, err := tx.Exec(ctx, `INSERT INTO messages (thread_id, sender_is_coach, text) VALUES ($1,true,$2)`, threadID, reply); err != nil {
			return err
		}
	}
	return nil
}
