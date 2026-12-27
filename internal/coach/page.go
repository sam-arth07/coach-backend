package coach

import (
	"context"
	_ "embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Chat apps make a link only out of a web address, so a shared coach is a web
// page. Its button opens the coach in the app.
const (
	appLink = "coachapp://coach/"
	// The newest signed APK.
	androidDownload = "https://github.com/sam-arth07/Coach/releases/latest"
)

//go:embed page.html
var pageHTML string

var pageTemplate = template.Must(template.New("page").Parse(pageHTML))

type page struct {
	// Coach is nil when there is nobody to show.
	Coach *Coach
	// Failed means that trying again may help.
	Failed bool
	// Photo is absolute, because the preview in a chat needs that.
	Photo string
	// Rating is empty until someone has rated the coach.
	Rating string
	Place  string
	// Days are the next ones with free times, none for a coach who can't be booked now.
	Days []freeDay
	// TimeZone is what the times are in, like "IST".
	TimeZone string
	AppLink  template.URL
	Download string
}

func (h *Handler) getCoachPage(w http.ResponseWriter, r *http.Request) {
	status := http.StatusOK
	content := page{Download: androidDownload}
	coach, err := h.findCoach(r)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		status = http.StatusNotFound
	case err != nil:
		slog.ErrorContext(r.Context(), "coach page", "error", err)
		status = http.StatusInternalServerError
		content.Failed = true
	default:
		content.Coach = &coach
		content.Photo = absoluteURL(r, coach.PhotoURL)
		content.Place = placeLabel(coach)
		content.addTimes(h.freeTimes(r.Context(), coach))
		if coach.Rating != nil {
			content.Rating = strconv.FormatFloat(*coach.Rating, 'f', 1, 64)
		}
		// The template only lets web addresses through by itself. The id is a UUID.
		content.AppLink = template.URL(appLink + coach.ID) //nolint:gosec // see above
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' https:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	if err := pageTemplate.Execute(w, content); err != nil {
		slog.WarnContext(r.Context(), "coach page", "error", err)
	}
}

// findCoach returns pgx.ErrNoRows for an address that isn't a coach's.
func (h *Handler) findCoach(r *http.Request) (Coach, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return Coach{}, pgx.ErrNoRows
	}
	return h.repo.GetCoachByID(r.Context(), id)
}

// maxDays keeps the page short. The app has all of them.
const maxDays = 4

type freeDay struct{ Day, Times string }

// freeTimes gives none if they can't be loaded, because the page is useful without.
func (h *Handler) freeTimes(ctx context.Context, c Coach) []time.Time {
	id, err := uuid.Parse(c.ID)
	if err != nil || h.calendar == nil || !c.AcceptingRequests {
		return nil
	}
	times, err := h.calendar.FreeTimes(ctx, id)
	if err != nil {
		slog.ErrorContext(ctx, "coach page: free times", "error", err)
	}
	return times
}

// addTimes groups the times, which are in order, by day.
func (p *page) addTimes(times []time.Time) {
	for len(times) > 0 && len(p.Days) < maxDays {
		day := times[0].Format("Mon 2 Jan")
		end := slices.IndexFunc(times, func(t time.Time) bool { return t.Format("Mon 2 Jan") != day })
		if end < 0 {
			end = len(times)
		}
		p.Days = append(p.Days, freeDay{Day: day, Times: timesLabel(times[:end])})
		p.TimeZone = times[0].Format("MST")
		times = times[end:]
	}
}

// timesLabel writes the times of one day like "7, 8:30 AM, 5 PM".
func timesLabel(times []time.Time) string {
	parts := make([]string, len(times))
	for i, t := range times {
		parts[i] = strings.TrimSuffix(t.Format("3:04"), ":00")
		if half := t.Format("PM"); i == len(times)-1 || times[i+1].Format("PM") != half {
			parts[i] += " " + half
		}
	}
	return strings.Join(parts, ", ")
}

func placeLabel(c Coach) string {
	label := map[string]string{"REMOTE": "Online", "IN_PERSON": "In person", "BOTH": "Online or in person"}[c.DeliveryMode]
	if c.DeliveryMode != "REMOTE" && c.Location != "" {
		label += ", " + c.Location
	}
	return label
}

// absoluteURL completes a ref that is relative to this API.
func absoluteURL(r *http.Request, ref *string) string {
	if ref == nil {
		return ""
	}
	if !strings.HasPrefix(*ref, "/") {
		return *ref
	}
	scheme := "http"
	// The host's proxy ends TLS.
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host + *ref
}
