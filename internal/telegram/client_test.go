package telegram

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeAPI is a stand-in Bot API server that records requests and replays
// scripted responses.
type fakeAPI struct {
	mu       sync.Mutex
	requests []recordedRequest
	// responses maps a method name to a queue of responses; the last one repeats.
	responses map[string][]string
	nextMsgID int64
}

type recordedRequest struct {
	Method  string
	Payload map[string]any
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{responses: map[string][]string{}, nextMsgID: 100}
}

func (f *fakeAPI) queue(method string, bodies ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.responses[method] = append(f.responses[method], bodies...)
}

func (f *fakeAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		method := parts[len(parts)-1]

		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)

		f.mu.Lock()
		f.requests = append(f.requests, recordedRequest{Method: method, Payload: payload})

		var resp string
		if q := f.responses[method]; len(q) > 0 {
			resp = q[0]
			if len(q) > 1 {
				f.responses[method] = q[1:]
			}
		} else {
			f.nextMsgID++
			resp = `{"ok":true,"result":{"message_id":` + itoaTest(f.nextMsgID) + `}}`
		}
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		// Telegram returns the HTTP status matching error_code; mirror that.
		var probe apiResponse
		_ = json.Unmarshal([]byte(resp), &probe)
		if !probe.OK && probe.ErrorCode != 0 {
			w.WriteHeader(probe.ErrorCode)
		}
		_, _ = w.Write([]byte(resp))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (f *fakeAPI) calls(method string) []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []recordedRequest
	for _, r := range f.requests {
		if r.Method == method {
			out = append(out, r)
		}
	}
	return out
}

func itoaTest(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func newTestClient(t *testing.T, f *fakeAPI) *Client {
	srv := f.server(t)
	c := NewClient("test-token", "-1001234567890", quietLogger())
	c.BaseURL = srv.URL
	return c
}

func TestSendBasic(t *testing.T) {
	f := newFakeAPI()
	f.queue("sendMessage", `{"ok":true,"result":{"message_id":4242}}`)
	c := newTestClient(t, f)

	id, err := c.Send(context.Background(), SendRequest{Text: "hello", IdempotencyKey: "k1"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if id != 4242 {
		t.Errorf("message id = %d, want 4242", id)
	}

	calls := f.calls("sendMessage")
	if len(calls) != 1 {
		t.Fatalf("got %d sendMessage calls, want 1", len(calls))
	}
	if got := calls[0].Payload["parse_mode"]; got != "HTML" {
		t.Errorf("parse_mode = %v, want HTML", got)
	}
	if got := calls[0].Payload["chat_id"]; got != "-1001234567890" {
		t.Errorf("chat_id = %v", got)
	}
}

func TestSendThreadsReplies(t *testing.T) {
	f := newFakeAPI()
	c := newTestClient(t, f)

	if _, err := c.Send(context.Background(), SendRequest{
		Text: "follow-up", ReplyTo: 4242, IdempotencyKey: "k2",
	}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	calls := f.calls("sendMessage")
	rp, ok := calls[0].Payload["reply_parameters"].(map[string]any)
	if !ok {
		t.Fatalf("reply_parameters missing: %+v", calls[0].Payload)
	}
	if got := rp["message_id"]; got != float64(4242) {
		t.Errorf("reply_parameters.message_id = %v, want 4242", got)
	}
	if got := rp["allow_sending_without_reply"]; got != true {
		t.Errorf("allow_sending_without_reply = %v, want true", got)
	}
}

// If the root message was deleted, the follow-up must still be delivered, just
// unthreaded. Losing the thread beats losing the notification.
func TestSendFallsBackWhenReplyTargetIsGone(t *testing.T) {
	f := newFakeAPI()
	f.queue("sendMessage",
		`{"ok":false,"error_code":400,"description":"Bad Request: message to be replied not found"}`,
		`{"ok":true,"result":{"message_id":777}}`)
	c := newTestClient(t, f)

	id, err := c.Send(context.Background(), SendRequest{
		Text: "follow-up", ReplyTo: 4242, IdempotencyKey: "k3",
	})
	if err != nil {
		t.Fatalf("Send should have recovered, got: %v", err)
	}
	if id != 777 {
		t.Errorf("message id = %d, want 777", id)
	}

	calls := f.calls("sendMessage")
	if len(calls) != 2 {
		t.Fatalf("got %d sendMessage calls, want 2 (threaded then unthreaded)", len(calls))
	}
	if _, has := calls[0].Payload["reply_parameters"]; !has {
		t.Error("the first attempt should have been threaded")
	}
	if _, has := calls[1].Payload["reply_parameters"]; has {
		t.Error("the retry should NOT have been threaded")
	}
}

// Other 400s are real failures and must not be retried unthreaded.
func TestSendDoesNotRetryOnOtherBadRequests(t *testing.T) {
	f := newFakeAPI()
	f.queue("sendMessage",
		`{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities"}`)
	c := newTestClient(t, f)

	_, err := c.Send(context.Background(), SendRequest{
		Text: "<broken", ReplyTo: 4242, IdempotencyKey: "k4",
	})
	if err == nil {
		t.Fatal("want an error for a malformed-HTML 400")
	}
	if n := len(f.calls("sendMessage")); n != 1 {
		t.Errorf("got %d attempts, want 1 (no unthreaded retry)", n)
	}
}

// A 429 must be honoured according to retry_after, not a fixed backoff.
func TestSendHonoursRetryAfter(t *testing.T) {
	f := newFakeAPI()
	f.queue("sendMessage",
		`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":1}}`,
		`{"ok":true,"result":{"message_id":999}}`)
	c := newTestClient(t, f)

	start := time.Now()
	id, err := c.Send(context.Background(), SendRequest{Text: "hi", IdempotencyKey: "k5"})
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("Send should have retried after the rate limit: %v", err)
	}
	if id != 999 {
		t.Errorf("message id = %d, want 999", id)
	}
	if elapsed < 900*time.Millisecond {
		t.Errorf("returned after %v, want at least the 1s retry_after", elapsed)
	}
	if n := len(f.calls("sendMessage")); n != 2 {
		t.Errorf("got %d attempts, want 2", n)
	}
}

// A retry_after longer than the inline budget is handed back so Temporal owns
// the wait rather than a worker slot sitting idle for minutes.
func TestSendGivesUpOnLongRetryAfter(t *testing.T) {
	f := newFakeAPI()
	f.queue("sendMessage",
		`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":600}}`)
	c := newTestClient(t, f)

	start := time.Now()
	_, err := c.Send(context.Background(), SendRequest{Text: "hi", IdempotencyKey: "k6"})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("want an error when retry_after exceeds the inline budget")
	}
	if elapsed > 5*time.Second {
		t.Errorf("waited %v inline, should have returned promptly", elapsed)
	}

	var apiErr *APIError
	if !asAPIError(err, &apiErr) {
		t.Fatalf("want an *APIError, got %T", err)
	}
	if !apiErr.IsRateLimit() {
		t.Error("error should report itself as a rate limit")
	}
	if apiErr.IsPermanent() {
		t.Error("a 429 must not be permanent; Temporal should retry it")
	}
}

// The in-process dedupe absorbs activity retries within a worker's lifetime.
func TestSendIsIdempotentWithinProcess(t *testing.T) {
	f := newFakeAPI()
	c := newTestClient(t, f)

	first, err := c.Send(context.Background(), SendRequest{Text: "once", IdempotencyKey: "same-key"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Send(context.Background(), SendRequest{Text: "once", IdempotencyKey: "same-key"})
	if err != nil {
		t.Fatal(err)
	}

	if first != second {
		t.Errorf("the same key returned two ids: %d and %d", first, second)
	}
	if n := len(f.calls("sendMessage")); n != 1 {
		t.Errorf("got %d sendMessage calls for one key, want 1", n)
	}
}

// An empty idempotency key must not collapse unrelated messages together.
func TestEmptyIdempotencyKeyDoesNotDedupe(t *testing.T) {
	f := newFakeAPI()
	c := newTestClient(t, f)

	if _, err := c.Send(context.Background(), SendRequest{Text: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Send(context.Background(), SendRequest{Text: "b"}); err != nil {
		t.Fatal(err)
	}
	if n := len(f.calls("sendMessage")); n != 2 {
		t.Errorf("got %d calls, want 2", n)
	}
}

func TestPermanentErrors(t *testing.T) {
	cases := []struct {
		code int
		desc string
		want bool
	}{
		{401, "Unauthorized", true},
		{403, "Forbidden: bot is not a member of the channel chat", true},
		{400, "Bad Request: can't parse entities", true},
		{400, "Bad Request: message to be replied not found", false},
		{429, "Too Many Requests", false},
		{500, "Internal Server Error", false},
	}
	for _, tc := range cases {
		e := &APIError{Code: tc.code, Description: tc.desc}
		if got := e.IsPermanent(); got != tc.want {
			t.Errorf("APIError{%d, %q}.IsPermanent() = %v, want %v", tc.code, tc.desc, got, tc.want)
		}
	}
}

func TestPinDisclaimerSkipsWhenAlreadyPinned(t *testing.T) {
	f := newFakeAPI()
	f.queue("getChat", `{"ok":true,"result":{"id":-100,"pinned_message":{"message_id":55}}}`)
	c := newTestClient(t, f)

	id, pinned, err := c.PinDisclaimerIfAbsent(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if id != 55 {
		t.Errorf("id = %d, want the existing pinned message 55", id)
	}
	if pinned {
		t.Error("pinned = true, want false: it was already pinned")
	}
	if n := len(f.calls("sendMessage")); n != 0 {
		t.Errorf("posted %d messages, want 0 when a pin already exists", n)
	}
}

func TestPinDisclaimerPostsWhenAbsent(t *testing.T) {
	f := newFakeAPI()
	f.queue("getChat", `{"ok":true,"result":{"id":-100}}`)
	f.queue("sendMessage", `{"ok":true,"result":{"message_id":66}}`)
	f.queue("pinChatMessage", `{"ok":true,"result":true}`)
	c := newTestClient(t, f)

	id, pinned, err := c.PinDisclaimerIfAbsent(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if id != 66 || !pinned {
		t.Errorf("id = %d, pinned = %v, want 66 and true", id, pinned)
	}

	sent := f.calls("sendMessage")
	if len(sent) != 1 {
		t.Fatalf("got %d sendMessage calls, want 1", len(sent))
	}
	text, _ := sent[0].Payload["text"].(string)
	if !strings.Contains(text, "Unofficial, automated service") {
		t.Errorf("wrong disclaimer text: %q", text)
	}

	if n := len(f.calls("pinChatMessage")); n != 1 {
		t.Errorf("got %d pinChatMessage calls, want 1", n)
	}
}

func TestDryRunClient(t *testing.T) {
	d := NewDryRunClient(quietLogger())

	first, err := d.Send(context.Background(), SendRequest{Text: "root", IdempotencyKey: "a"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := d.Send(context.Background(), SendRequest{Text: "reply", ReplyTo: first, IdempotencyKey: "b"})
	if err != nil {
		t.Fatal(err)
	}

	if first == 0 || second == 0 {
		t.Error("dry-run ids must be non-zero so threading is still exercised")
	}
	if first == second {
		t.Error("dry-run ids must increment")
	}

	msgs := d.Messages()
	if len(msgs) != 2 {
		t.Fatalf("recorded %d messages, want 2", len(msgs))
	}
	if msgs[1].ReplyTo != first {
		t.Errorf("reply threaded to %d, want %d", msgs[1].ReplyTo, first)
	}
}

// Poster is the interface the activities depend on; both implementations must
// satisfy it.
func TestPosterImplementations(t *testing.T) {
	var _ Poster = (*Client)(nil)
	var _ Poster = (*DryRunClient)(nil)
}
