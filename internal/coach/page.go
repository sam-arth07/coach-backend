package coach

import (
	_ "embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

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
	Rating   string
	Place    string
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
