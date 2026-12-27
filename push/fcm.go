package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

var (
	// ErrUnregistered means the app was uninstalled or signed out on the device.
	ErrUnregistered = errors.New("push: device is no longer registered")
	// ErrRejected means sending the same message again can't work.
	ErrRejected = errors.New("push: message rejected")
)

// RetryError is a failure that may pass.
type RetryError struct {
	// After is the shortest wait FCM asked for, zero if it didn't.
	After time.Duration
	Err   error
}

func (e *RetryError) Error() string { return e.Err.Error() }
func (e *RetryError) Unwrap() error { return e.Err }

// quotaWait is what FCM asks for after a 429 without a Retry-After header.
const quotaWait = time.Minute

// FCM sends through the FCM HTTP v1 API. It is called directly because Google's
// Admin SDK doubles the size of the server and hides its own retries inside a send.
type FCM struct {
	url    string
	client *http.Client
}

// NewFCM takes the JSON key of a service account that may send messages:
// Firebase console, Project settings, Service accounts, Generate new private key.
func NewFCM(serviceAccountJSON []byte) (*FCM, error) {
	// Access tokens are fetched without the context of a send, so the time limit
	// has to be on the client. Without one, a stalled fetch would stop all sending.
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Timeout: attemptTimeout})
	creds, err := google.CredentialsFromJSONWithType(ctx, serviceAccountJSON, google.ServiceAccount,
		"https://www.googleapis.com/auth/firebase.messaging")
	if err != nil {
		return nil, fmt.Errorf("push: read service account: %w", err)
	}
	if creds.ProjectID == "" {
		return nil, errors.New("push: service account has no project_id")
	}
	client := oauth2.NewClient(ctx, creds.TokenSource)
	client.Timeout = attemptTimeout
	return &FCM{
		url:    "https://fcm.googleapis.com/v1/projects/" + creds.ProjectID + "/messages:send",
		client: client,
	}, nil
}

type object = map[string]any

// maxTTL is the longest FCM allows. It refuses a message with more.
const maxTTL = 28 * 24 * time.Hour

// fcmRequest doesn't say which platform the device is, because FCM picks the
// "android" or the "apns" part itself.
//
// Android gets the text as data, which the app's push module turns into a
// notification. If FCM built it, a phone that was offline would get only the
// last few: FCM collapses such messages, whatever collapse key they have, and
// keeps up to 100 of these.
func fcmRequest(deviceID string, m Message, ttl time.Duration, now time.Time) object {
	seconds := int64(min(max(ttl, 0), maxTTL) / time.Second)

	isSilent := m.Title == "" && m.Body == ""
	androidData := map[string]string{}
	maps.Copy(androidData, m.Data)

	apnsHeaders := object{
		"apns-push-type":  "alert",
		"apns-priority":   "10",
		"apns-expiration": strconv.FormatInt(now.Unix()+seconds, 10),
	}
	aps := object{}
	if isSilent {
		// Apple refuses these with a higher priority.
		apnsHeaders["apns-push-type"] = "background"
		apnsHeaders["apns-priority"] = "5"
	} else {
		androidData["push.title"], androidData["push.body"] = m.Title, m.Body
		aps["alert"], aps["sound"] = object{"title": m.Title, "body": m.Body}, "default"
	}
	apnsPayload := object{"aps": aps}
	if m.Unschedule != "" {
		androidData["push.unschedule"] = m.Unschedule
		apnsPayload["push.unschedule"] = m.Unschedule
		// Wakes the app, which has to do it.
		aps["content-available"] = 1
	}
	if m.CollapseKey != "" {
		androidData["push.tag"] = m.CollapseKey
		apnsHeaders["apns-collapse-id"] = m.CollapseKey
		aps["thread-id"] = m.CollapseKey
	}
	if m.Channel != "" {
		androidData["push.channel"] = m.Channel
	}
	message := object{
		"fid": deviceID,
		"android": object{
			"priority": "HIGH", // wakes a phone that is dozing
			"ttl":      strconv.FormatInt(seconds, 10) + "s",
			"data":     androidData,
		},
		"apns": object{"headers": apnsHeaders, "payload": apnsPayload},
	}
	if len(m.Data) > 0 {
		message["data"] = m.Data
	}
	return object{"message": message}
}

// Send implements Sender.
func (f *FCM) Send(ctx context.Context, deviceID string, m Message, ttl time.Duration) error {
	body, err := json.Marshal(fcmRequest(deviceID, m, ttl, time.Now()))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRejected, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("push: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		return &RetryError{Err: fmt.Errorf("push: call FCM: %w", err)}
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	if err != nil {
		return &RetryError{Err: fmt.Errorf("push: read FCM answer: %w", err)}
	}
	return fcmError(resp.StatusCode, resp.Header, answer)
}

func fcmError(status int, header http.Header, body []byte) error {
	var answer struct {
		Error struct {
			Message string `json:"message"`
			Details []struct {
				ErrorCode       string `json:"errorCode"`
				FieldViolations []struct {
					Field string `json:"field"`
				} `json:"fieldViolations"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &answer) // a proxy's error page isn't JSON; the status is enough
	code := ""
	badDevice := false
	for _, d := range answer.Error.Details {
		if d.ErrorCode != "" {
			code = d.ErrorCode
		}
		for _, v := range d.FieldViolations {
			badDevice = badDevice || strings.HasSuffix(v.Field, "fid")
		}
	}
	err := fmt.Errorf("FCM answered %d %s: %s", status, code, answer.Error.Message)

	switch {
	case code == "UNREGISTERED", badDevice:
		return fmt.Errorf("%w: %w", ErrUnregistered, err)
	// A mismatch means the app and the key are from different Firebase projects.
	// That is a setup mistake, so the devices are kept.
	case status == http.StatusBadRequest, code == "SENDER_ID_MISMATCH":
		return fmt.Errorf("%w: %w", ErrRejected, err)
	case status == http.StatusTooManyRequests:
		return &RetryError{After: retryAfter(header, quotaWait), Err: err}
	default:
		// Also 401, 403 and a 404 without UNREGISTERED: a wrong key or project.
		// Kept until it expires, so fixing the setup sends what is waiting.
		return &RetryError{After: retryAfter(header, 0), Err: err}
	}
}

func retryAfter(header http.Header, fallback time.Duration) time.Duration {
	seconds, err := strconv.Atoi(header.Get("Retry-After"))
	if err != nil || seconds < 0 {
		return fallback
	}
	return time.Duration(seconds) * time.Second
}
