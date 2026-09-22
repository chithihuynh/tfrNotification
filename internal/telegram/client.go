// Package telegram posts TFR notifications to a Telegram channel.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	apiBase        = "https://api.telegram.org"
	defaultTimeout = 30 * time.Second

	// maxInlineRetryAfter bounds how long a single activity attempt will sit in
	// a 429 sleep. Anything longer is handed back to Temporal as a retryable
	// error so the attempt does not hold a worker slot for minutes.
	maxInlineRetryAfter = 60 * time.Second
	maxInlineRetries    = 3
)

// SendRequest is one outgoing message.
type SendRequest struct {
	// Text is already-escaped HTML.
	Text string
	// ReplyTo threads this message under an earlier one. Zero means post at top level.
	ReplyTo int64
	// DisablePreview suppresses the link preview card for the FAA URL.
	DisablePreview bool
	// IdempotencyKey is "<workflowID>:<step>". The client refuses to send the
	// same key twice, which absorbs activity retries within a worker's lifetime.
	IdempotencyKey string
}

// Poster is the behaviour the activities depend on, so tests can substitute a
// recorder and DRY_RUN can substitute a logger.
type Poster interface {
	Send(ctx context.Context, req SendRequest) (messageID int64, err error)
	PinDisclaimerIfAbsent(ctx context.Context) (messageID int64, pinned bool, err error)
}

// Client talks to the Telegram Bot API over HTTP.
type Client struct {
	Token     string
	ChannelID string
	HTTP      *http.Client
	BaseURL   string // overridable in tests
	Log       *slog.Logger

	// sent absorbs duplicate sends caused by activity retries. It is per-process
	// and therefore best-effort: the durable guarantee lives in the workflow,
	// which records each step's message id in its own state and never asks for
	// the same step twice. See README "Idempotency".
	sentMu sync.Mutex
	sent   map[string]int64
}

// NewClient builds a live Bot API client.
func NewClient(token, channelID string, log *slog.Logger) *Client {
	if log == nil {
		log = slog.Default()
	}
	return &Client{
		Token:     token,
		ChannelID: channelID,
		HTTP:      &http.Client{Timeout: defaultTimeout},
		Log:       log,
		sent:      make(map[string]int64),
	}
}

// APIError is a non-ok response from the Bot API.
type APIError struct {
	Code        int
	Description string
	RetryAfter  time.Duration
	Method      string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram %s: %d %s", e.Method, e.Code, e.Description)
}

// IsRateLimit reports whether this is a 429.
func (e *APIError) IsRateLimit() bool { return e.Code == http.StatusTooManyRequests }

// IsMissingReplyTarget reports whether the failure is specifically "the message
// you tried to reply to is gone". Telegram signals this with a 400 and one of a
// small set of descriptions rather than a distinct code.
func (e *APIError) IsMissingReplyTarget() bool {
	if e.Code != http.StatusBadRequest {
		return false
	}
	d := strings.ToLower(e.Description)
	return strings.Contains(d, "replied message not found") ||
		strings.Contains(d, "message to be replied not found") ||
		strings.Contains(d, "reply message not found") ||
		strings.Contains(d, "message to reply not found")
}

// IsPermanent reports whether retrying could ever help. Bad tokens, missing
// permissions and malformed HTML will fail identically forever.
func (e *APIError) IsPermanent() bool {
	switch e.Code {
	case http.StatusUnauthorized, http.StatusForbidden:
		return true
	case http.StatusBadRequest:
		// A missing reply target is recoverable by re-sending unthreaded, so it
		// is not permanent from the caller's point of view.
		return !e.IsMissingReplyTarget()
	}
	return false
}

type apiResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  *struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

type messageResult struct {
	MessageID int64 `json:"message_id"`
}

// Send posts a message, threading it under ReplyTo when set.
//
// If the reply target has been deleted, the message is re-sent unthreaded rather
// than failing: losing the thread is much better than losing the notification.
func (c *Client) Send(ctx context.Context, req SendRequest) (int64, error) {
	if id, ok := c.alreadySent(req.IdempotencyKey); ok {
		c.Log.Info("skipping duplicate send", "key", req.IdempotencyKey, "message_id", id)
		return id, nil
	}

	id, err := c.sendMessage(ctx, req)

	var apiErr *APIError
	if err != nil && req.ReplyTo != 0 && asAPIError(err, &apiErr) && apiErr.IsMissingReplyTarget() {
		c.Log.Warn("reply target missing; posting unthreaded",
			"reply_to", req.ReplyTo, "key", req.IdempotencyKey, "description", apiErr.Description)
		unthreaded := req
		unthreaded.ReplyTo = 0
		id, err = c.sendMessage(ctx, unthreaded)
	}

	if err != nil {
		return 0, err
	}
	c.recordSent(req.IdempotencyKey, id)
	return id, nil
}

func (c *Client) sendMessage(ctx context.Context, req SendRequest) (int64, error) {
	payload := map[string]any{
		"chat_id":    c.ChannelID,
		"text":       req.Text,
		"parse_mode": "HTML",
	}
	if req.DisablePreview {
		payload["link_preview_options"] = map[string]any{"is_disabled": true}
	}
	if req.ReplyTo != 0 {
		payload["reply_parameters"] = map[string]any{
			"message_id": req.ReplyTo,
			// Belt and braces alongside the explicit fallback in Send: if the
			// root is gone, Telegram delivers the message anyway instead of
			// erroring. The fallback still exists because older Bot API
			// versions ignore this flag.
			"allow_sending_without_reply": true,
		}
	}

	raw, err := c.call(ctx, "sendMessage", payload)
	if err != nil {
		return 0, err
	}
	var m messageResult
	if err := json.Unmarshal(raw, &m); err != nil {
		return 0, fmt.Errorf("decode sendMessage result: %w", err)
	}
	return m.MessageID, nil
}

// PinDisclaimerIfAbsent posts and pins the standing disclaimer unless the
// channel already has a pinned message. It returns the pinned message id and
// whether this call was the one that pinned it.
func (c *Client) PinDisclaimerIfAbsent(ctx context.Context) (int64, bool, error) {
	raw, err := c.call(ctx, "getChat", map[string]any{"chat_id": c.ChannelID})
	if err != nil {
		return 0, false, fmt.Errorf("getChat: %w", err)
	}
	var chat struct {
		PinnedMessage *messageResult `json:"pinned_message"`
	}
	if err := json.Unmarshal(raw, &chat); err != nil {
		return 0, false, fmt.Errorf("decode getChat result: %w", err)
	}
	if chat.PinnedMessage != nil && chat.PinnedMessage.MessageID != 0 {
		return chat.PinnedMessage.MessageID, false, nil
	}

	id, err := c.Send(ctx, SendRequest{
		Text:           PinnedDisclaimer,
		DisablePreview: true,
		IdempotencyKey: "channel:pinned-disclaimer",
	})
	if err != nil {
		return 0, false, fmt.Errorf("post disclaimer: %w", err)
	}

	if _, err := c.call(ctx, "pinChatMessage", map[string]any{
		"chat_id":              c.ChannelID,
		"message_id":           id,
		"disable_notification": true,
	}); err != nil {
		return id, false, fmt.Errorf("pinChatMessage: %w", err)
	}
	return id, true, nil
}

// call performs one Bot API method, honouring 429 retry_after inline for short
// waits and surfacing it on the error for long ones.
func (c *Client) call(ctx context.Context, method string, payload map[string]any) (json.RawMessage, error) {
	var lastErr error

	for attempt := 0; attempt < maxInlineRetries; attempt++ {
		raw, err := c.callOnce(ctx, method, payload)
		if err == nil {
			return raw, nil
		}
		lastErr = err

		var apiErr *APIError
		if !asAPIError(err, &apiErr) || !apiErr.IsRateLimit() {
			return nil, err
		}

		wait := apiErr.RetryAfter
		if wait <= 0 {
			wait = time.Second
		}
		if wait > maxInlineRetryAfter {
			// Too long to hold the attempt open. Hand it back so Temporal's
			// retry policy owns the wait; the error stays retryable.
			c.Log.Warn("telegram rate limited beyond inline budget",
				"method", method, "retry_after", wait)
			return nil, err
		}

		c.Log.Warn("telegram rate limited; honouring retry_after",
			"method", method, "retry_after", wait, "attempt", attempt+1)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil, lastErr
}

func (c *Client) callOnce(ctx context.Context, method string, payload map[string]any) (json.RawMessage, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	base := c.BaseURL
	if base == "" {
		base = apiBase
	}
	url := fmt.Sprintf("%s/bot%s/%s", base, c.Token, method)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: defaultTimeout}
	}
	resp, err := hc.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}

	var parsed apiResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return nil, fmt.Errorf("telegram %s: HTTP %d, undecodable body: %w", method, resp.StatusCode, err)
	}
	if parsed.OK {
		return parsed.Result, nil
	}

	apiErr := &APIError{
		Code:        parsed.ErrorCode,
		Description: parsed.Description,
		Method:      method,
	}
	if apiErr.Code == 0 {
		apiErr.Code = resp.StatusCode
	}
	if parsed.Parameters != nil && parsed.Parameters.RetryAfter > 0 {
		apiErr.RetryAfter = time.Duration(parsed.Parameters.RetryAfter) * time.Second
	}
	return nil, apiErr
}

func (c *Client) alreadySent(key string) (int64, bool) {
	if key == "" {
		return 0, false
	}
	c.sentMu.Lock()
	defer c.sentMu.Unlock()
	id, ok := c.sent[key]
	return id, ok
}

func (c *Client) recordSent(key string, id int64) {
	if key == "" {
		return
	}
	c.sentMu.Lock()
	defer c.sentMu.Unlock()
	c.sent[key] = id
}

// asAPIError is errors.As specialised to *APIError, kept in one place so the
// two call sites read the same.
func asAPIError(err error, target **APIError) bool {
	for e := err; e != nil; {
		if ae, ok := e.(*APIError); ok {
			*target = ae
			return true
		}
		u, ok := e.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		e = u.Unwrap()
	}
	return false
}

// DryRunClient logs what would be posted and hands back synthetic message ids.
// The ids increment so that reply threading is still exercised end to end.
type DryRunClient struct {
	Log  *slog.Logger
	next atomic.Int64

	mu   sync.Mutex
	Sent []SendRequest // recorded for tests and for eyeballing a dry run
}

// NewDryRunClient builds a Poster that never touches the network.
func NewDryRunClient(log *slog.Logger) *DryRunClient {
	if log == nil {
		log = slog.Default()
	}
	d := &DryRunClient{Log: log}
	d.next.Store(1000)
	return d
}

// Send records and logs the message.
func (d *DryRunClient) Send(_ context.Context, req SendRequest) (int64, error) {
	id := d.next.Add(1)
	d.mu.Lock()
	d.Sent = append(d.Sent, req)
	d.mu.Unlock()

	d.Log.Info("DRY_RUN would post to Telegram",
		"message_id", id,
		"reply_to", req.ReplyTo,
		"key", req.IdempotencyKey,
		"text", req.Text)
	return id, nil
}

// PinDisclaimerIfAbsent logs the pin that would have happened.
func (d *DryRunClient) PinDisclaimerIfAbsent(ctx context.Context) (int64, bool, error) {
	id, err := d.Send(ctx, SendRequest{
		Text:           PinnedDisclaimer,
		DisablePreview: true,
		IdempotencyKey: "channel:pinned-disclaimer",
	})
	if err != nil {
		return 0, false, err
	}
	d.Log.Info("DRY_RUN would pin disclaimer", "message_id", id)
	return id, true, nil
}

// Messages returns a copy of everything recorded so far.
func (d *DryRunClient) Messages() []SendRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]SendRequest, len(d.Sent))
	copy(out, d.Sent)
	return out
}
