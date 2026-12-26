package apitest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"coach-backend/internal/coach"
	"coach-backend/internal/coachee"
	"coach-backend/internal/messaging"
)

const photoBytes = "\xff\xd8\xff\xe0 not really a photo"

func (a *api) put(url, contentType, body string) int {
	req := httptest.NewRequest("PUT", url, strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()
	a.handler.ServeHTTP(w, req)
	return w.Code
}

func (a *api) uploadPhoto(u *user) string {
	a.t.Helper()
	var presigned struct{ UploadURL, Ref string }
	a.do(u, "POST", "/media/presign", obj{"contentType": "image/jpeg"}, http.StatusOK, &presigned)
	if code := a.put(presigned.UploadURL, "image/jpeg", photoBytes); code != http.StatusOK {
		a.t.Fatalf("upload: status = %d", code)
	}
	return presigned.Ref
}

func TestCoachPhotosReachTheMarketplace(t *testing.T) {
	a := newAPI(t)
	c := a.newCoach()
	selfie, gallery := a.uploadPhoto(c), []string{a.uploadPhoto(c), a.uploadPhoto(c)}

	body := profileBody()
	body["photoRef"], body["galleryRefs"] = selfie, gallery
	var saved coach.CoachProfile
	a.do(c, "PUT", "/me/coach-profile", body, http.StatusOK, &saved)

	// The app sends back what it was given; that must not lose anything.
	body["photoRef"], body["galleryRefs"] = saved.PhotoRef, saved.GalleryRefs
	a.do(c, "PUT", "/me/coach-profile", body, http.StatusOK, nil)

	var p page[coach.Coach]
	a.do(nil, "GET", "/coaches/ranked", nil, http.StatusOK, &p)
	got := p.Items[0]
	if got.PhotoURL == nil || *got.PhotoURL != selfie || len(got.PhotoGallery) != 2 ||
		got.PhotoGallery[0] != gallery[0] || got.PhotoGallery[1] != gallery[1] {
		t.Fatalf("photos = %v, %v; want %v, %v", got.PhotoURL, got.PhotoGallery, selfie, gallery)
	}
	w := a.request(nil, "GET", *got.PhotoURL, nil)
	if w.Code != http.StatusOK || w.Body.String() != photoBytes || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("GET photo: %d %q %q", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
}

func TestProfilesOnlyAcceptOwnPhotos(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newCoach(), a.newLearner("Ravi")
	theirs := a.uploadPhoto(learner)

	for _, ref := range []string{theirs, "https://example.com/tracker.gif"} {
		photo, gallery := profileBody(), profileBody()
		photo["photoRef"], gallery["galleryRefs"] = ref, []string{ref}
		a.do(c, "PUT", "/me/coach-profile", photo, http.StatusUnprocessableEntity, nil)
		a.do(c, "PUT", "/me/coach-profile", gallery, http.StatusUnprocessableEntity, nil)
	}

	var saved coachee.CoacheeProfile
	a.do(learner, "PUT", "/me/coachee-profile", obj{"name": "Ravi", "photoRef": theirs, "location": ""}, http.StatusOK, &saved)
	if saved.PhotoRef == nil || *saved.PhotoRef != theirs {
		t.Errorf("photoRef = %v, want %q", saved.PhotoRef, theirs)
	}
	a.do(learner, "PUT", "/me/coachee-profile", obj{"name": "Ravi", "photoRef": a.uploadPhoto(c), "location": ""},
		http.StatusUnprocessableEntity, nil)
}

func TestUploadLinkIsLimited(t *testing.T) {
	a := newAPI(t)
	c := a.newCoach()
	a.do(nil, "POST", "/media/presign", obj{"contentType": "image/jpeg"}, http.StatusUnauthorized, nil)

	var one, two struct{ UploadURL, Ref string }
	a.do(c, "POST", "/media/presign", obj{"contentType": "image/jpeg"}, http.StatusOK, &one)
	a.do(c, "POST", "/media/presign", obj{"contentType": "image/jpeg"}, http.StatusOK, &two)
	_, query, _ := strings.Cut(one.UploadURL, "?")

	for name, code := range map[string]int{
		"no signature":       a.put(one.Ref, "image/jpeg", photoBytes),
		"another photo":      a.put(two.Ref+"?"+query, "image/jpeg", photoBytes),
		"other content type": a.put(one.UploadURL, "text/html", photoBytes),
		"moved deadline":     a.put(strings.Replace(one.UploadURL, "expires=", "expires=9", 1), "image/jpeg", photoBytes),
	} {
		if code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", name, code)
		}
	}
	if code := a.put(one.UploadURL, "image/jpeg", strings.Repeat("x", 10<<20+1)); code != http.StatusRequestEntityTooLarge {
		t.Errorf("too large: status = %d, want 413", code)
	}
	a.do(nil, "GET", one.Ref, nil, http.StatusNotFound, nil)
	a.do(nil, "GET", "/media/"+c.id.String()+"/..%2f..%2fsecret", nil, http.StatusNotFound, nil)
}

func TestThreadShowsThePhotoOfTheOtherPerson(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newCoach(), a.newLearner("Meera")
	id := a.newThread(learner, c).ID
	if ref := a.threads(c, "coach")[0].PhotoRef; ref != nil {
		t.Errorf("photo of someone without one = %q", *ref)
	}

	coachs, learners := a.uploadPhoto(c), a.uploadPhoto(learner)
	a.do(learner, "PUT", "/me/coachee-profile", obj{"name": "Meera", "photoRef": learners, "location": ""}, http.StatusOK, nil)
	body := profileBody()
	body["photoRef"] = coachs
	a.do(c, "PUT", "/me/coach-profile", body, http.StatusOK, nil)
	check := func(got *string, want string) {
		t.Helper()
		if got == nil || *got != want {
			t.Errorf("photo = %v, want %q", got, want)
		}
	}
	check(a.threads(c, "coach")[0].PhotoRef, learners)
	check(a.threads(learner, "coachee")[0].PhotoRef, coachs)
	var one messaging.QueryThread
	a.do(c, "GET", "/threads/"+id, nil, http.StatusOK, &one)
	check(one.PhotoRef, learners)

	a.do(learner, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if ref := a.threads(c, "coach")[0].PhotoRef; ref != nil {
		t.Errorf("photo of someone who is gone = %q", *ref)
	}
}
