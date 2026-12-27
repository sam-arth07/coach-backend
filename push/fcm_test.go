package push

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFCMRequest(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &got); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	fcm := &FCM{url: server.URL, client: server.Client()}
	err := fcm.Send(context.Background(), "device", Message{
		Title: "Asha", Body: "See you at 5", CollapseKey: "chat-1", Data: map[string]string{"threadId": "1"},
	}, 90*time.Second)
	if err != nil {
		t.Fatal(err)
	}

	message := got["message"].(map[string]any)
	android := message["android"].(map[string]any)
	androidData := android["data"].(map[string]any)
	apns := message["apns"].(map[string]any)
	headers := apns["headers"].(map[string]any)
	alert := apns["payload"].(map[string]any)["aps"].(map[string]any)["alert"].(map[string]any)
	for name, pair := range map[string][2]any{
		"fid": {message["fid"], "device"},
		// With it, FCM would collapse the notifications of a phone that is offline.
		"notification":     {message["notification"], nil},
		"data":             {message["data"].(map[string]any)["threadId"], "1"},
		"android data":     {androidData["threadId"], "1"},
		"android title":    {androidData["push.title"], "Asha"},
		"android body":     {androidData["push.body"], "See you at 5"},
		"android tag":      {androidData["push.tag"], "chat-1"},
		"android priority": {android["priority"], "HIGH"},
		"android ttl":      {android["ttl"], "90s"},
		"ios title":        {alert["title"], "Asha"},
		"ios body":         {alert["body"], "See you at 5"},
		"ios collapse id":  {headers["apns-collapse-id"], "chat-1"},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s = %v, want %v", name, pair[0], pair[1])
		}
	}
}

func TestTTLStaysWithinWhatFCMAllows(t *testing.T) {
	now := time.Unix(1000, 0)
	message := fcmRequest("device", Message{Title: "Soon"}, 40*24*time.Hour, now)["message"].(object)
	if ttl := message["android"].(object)["ttl"]; ttl != "2419200s" {
		t.Errorf("android ttl = %v", ttl)
	}
	if expires := message["apns"].(object)["headers"].(object)["apns-expiration"]; expires != "2420200" {
		t.Errorf("ios expiration = %v", expires)
	}
}

func TestTakingBackAReminder(t *testing.T) {
	// Goes through JSON, as Firebase sees it.
	request := func(m Message) (androidData, headers, payload map[string]any) {
		raw, err := json.Marshal(fcmRequest("device", m, time.Hour, time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Message struct {
				Android struct{ Data map[string]any }
				APNS    struct{ Headers, Payload map[string]any }
			}
		}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		return got.Message.Android.Data, got.Message.APNS.Headers, got.Message.APNS.Payload
	}

	android, headers, payload := request(Message{Unschedule: "session-1"})
	aps := payload["aps"].(map[string]any)
	if len(android) != 1 || android["push.unschedule"] != "session-1" || payload["push.unschedule"] != "session-1" {
		t.Errorf("silent: android %v, ios %v", android, payload)
	}
	if headers["apns-push-type"] != "background" || headers["apns-priority"] != "5" || len(aps) != 1 || aps["content-available"] != 1.0 {
		t.Errorf("silent: headers %v, aps %v", headers, aps)
	}

	android, headers, payload = request(Message{Title: "Soon", Unschedule: "session-1"})
	aps = payload["aps"].(map[string]any)
	if android["push.title"] != "Soon" || headers["apns-push-type"] != "alert" || aps["alert"] == nil || aps["content-available"] != 1.0 {
		t.Errorf("shown: android %v, headers %v, aps %v", android, headers, aps)
	}
}

func TestFCMErrors(t *testing.T) {
	detail := func(s string) string { return `{"error":{"message":"m","details":[` + s + `]}}` }
	retry := errors.New("retry")
	tests := []struct {
		name       string
		status     int
		retryAfter string
		body       string
		want       error
		wantAfter  time.Duration
	}{
		{"uninstalled", 404, "", detail(`{"errorCode":"UNREGISTERED"}`), ErrUnregistered, 0},
		{"not a device id", 400, "", detail(`{"errorCode":"INVALID_ARGUMENT"},{"fieldViolations":[{"field":"message.fid"}]}`), ErrUnregistered, 0},
		{"bad message", 400, "", detail(`{"errorCode":"INVALID_ARGUMENT"}`), ErrRejected, 0},
		{"other Firebase project", 403, "", detail(`{"errorCode":"SENDER_ID_MISMATCH"}`), ErrRejected, 0},
		{"unknown project", 404, "", detail(``), retry, 0},
		{"wrong key", 401, "", detail(`{"errorCode":"THIRD_PARTY_AUTH_ERROR"}`), retry, 0},
		{"over quota", 429, "", detail(`{"errorCode":"QUOTA_EXCEEDED"}`), retry, time.Minute},
		{"overloaded", 503, "120", `<html>`, retry, 2 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := fcmError(tt.status, http.Header{"Retry-After": {tt.retryAfter}}, []byte(tt.body))
			var retryErr *RetryError
			if errors.As(err, &retryErr) {
				if tt.want != retry || retryErr.After != tt.wantAfter { //nolint:errorlint // comparing a marker
					t.Fatalf("retry after %v, want %v after %v", retryErr.After, tt.want, tt.wantAfter)
				}
			} else if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}

func TestBackoffGrowsToItsLimit(t *testing.T) {
	if got := backoff(1); got < minBackoff || got > minBackoff*3/2 {
		t.Errorf("first wait = %v", got)
	}
	for _, attempts := range []int{9, 100} {
		if got := backoff(attempts); got < maxBackoff || got > maxBackoff*3/2 {
			t.Errorf("wait after %d attempts = %v", attempts, got)
		}
	}
}
