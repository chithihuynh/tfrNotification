package faa

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	// ListURL is the unauthenticated JSON index of every active TFR.
	ListURL = "https://tfr.faa.gov/tfrapi/exportTfrList"

	defaultTimeout = 30 * time.Second
	maxBodyBytes   = 16 << 20 // 16 MiB; the largest live detail docs are ~1 MiB
	userAgent      = "tfr-notifier/1.0 (+https://github.com/chithihuynh/tfrNotification)"
)

// Client fetches the FAA TFR list and detail documents.
type Client struct {
	HTTP    *http.Client
	BaseURL string // overridable in tests; empty means the live FAA host
}

// NewClient returns a Client with sane timeouts.
func NewClient() *Client {
	return &Client{HTTP: &http.Client{Timeout: defaultTimeout}}
}

// FetchList returns the current TFR list.
func (c *Client) FetchList(ctx context.Context) ([]ListEntry, error) {
	body, err := c.get(ctx, c.url("/tfrapi/exportTfrList", ListURL))
	if err != nil {
		return nil, fmt.Errorf("fetch TFR list: %w", err)
	}
	var entries []ListEntry
	if err := json.Unmarshal(body, &entries); err != nil {
		return nil, fmt.Errorf("decode TFR list: %w", err)
	}
	return entries, nil
}

// FetchDetailXML returns the raw detail document for a NOTAM id.
func (c *Client) FetchDetailXML(ctx context.Context, notamID string) ([]byte, error) {
	path := "/download/detail_" + NormalizedID(notamID) + ".xml"
	body, err := c.get(ctx, c.url(path, DetailXMLURL(notamID)))
	if err != nil {
		return nil, fmt.Errorf("fetch detail for %s: %w", notamID, err)
	}
	return body, nil
}

// FetchDetail fetches and parses the detail document for a list entry.
func (c *Client) FetchDetail(ctx context.Context, entry ListEntry) (*TFR, error) {
	raw, err := c.FetchDetailXML(ctx, entry.NotamID)
	if err != nil {
		return nil, err
	}
	return ParseDetail(raw, entry)
}

func (c *Client) url(path, liveURL string) string {
	if c.BaseURL != "" {
		return c.BaseURL + path
	}
	return liveURL
}

func (c *Client) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json, application/xml;q=0.9, */*;q=0.8")

	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: defaultTimeout}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{StatusCode: resp.StatusCode, URL: url}
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
}

// HTTPError is a non-200 response from the FAA.
type HTTPError struct {
	StatusCode int
	URL        string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("GET %s: HTTP %d", e.URL, e.StatusCode)
}

// IsNotFound reports whether the FAA returned 404, which happens routinely when
// a NOTAM is dropped from the list between the index fetch and the detail fetch.
func (e *HTTPError) IsNotFound() bool { return e.StatusCode == http.StatusNotFound }

// DetailFetcher is the subset of Client the cache and activities depend on.
type DetailFetcher interface {
	FetchDetail(ctx context.Context, entry ListEntry) (*TFR, error)
}

// DetailCache memoises parsed details by NOTAM id so that a detail document is
// fetched once rather than on every five-minute poll. An entry is invalidated
// when the corresponding list entry changes, since that is the only signal the
// index gives us that the underlying NOTAM was amended.
type DetailCache struct {
	fetcher DetailFetcher
	ttl     time.Duration
	now     func() time.Time

	mu      sync.Mutex
	entries map[string]*cacheEntry
}

type cacheEntry struct {
	tfr       *TFR
	listKey   string
	fetchedAt time.Time
}

// DefaultCacheTTL bounds how stale a cached detail can get even if the list
// entry is byte-identical, so that an FAA-side edit invisible to the index is
// still picked up within the hour.
const DefaultCacheTTL = time.Hour

// NewDetailCache wraps a fetcher with a cache.
func NewDetailCache(f DetailFetcher, ttl time.Duration) *DetailCache {
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	return &DetailCache{
		fetcher: f,
		ttl:     ttl,
		now:     time.Now,
		entries: make(map[string]*cacheEntry),
	}
}

// listKey captures every field of the index entry that could signal an amendment.
func listKey(e ListEntry) string {
	return e.Type + "|" + e.Facility + "|" + e.State + "|" + e.Description + "|" + e.CreationDate
}

// Get returns the parsed detail for an entry, fetching only when the cache is
// cold, the list entry changed, or the TTL expired.
func (c *DetailCache) Get(ctx context.Context, entry ListEntry) (*TFR, error) {
	key := listKey(entry)

	c.mu.Lock()
	cached, ok := c.entries[entry.NotamID]
	fresh := ok && cached.listKey == key && c.now().Sub(cached.fetchedAt) < c.ttl
	if fresh {
		tfr := cached.tfr
		c.mu.Unlock()
		return tfr, nil
	}
	c.mu.Unlock()

	tfr, err := c.fetcher.FetchDetail(ctx, entry)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	c.entries[entry.NotamID] = &cacheEntry{tfr: tfr, listKey: key, fetchedAt: c.now()}
	c.mu.Unlock()
	return tfr, nil
}

// Forget drops a NOTAM from the cache; used when it leaves the FAA list.
func (c *DetailCache) Forget(notamID string) {
	c.mu.Lock()
	delete(c.entries, notamID)
	c.mu.Unlock()
}

// Retain drops every cached NOTAM not present in keep, bounding memory growth
// over a long-running worker.
func (c *DetailCache) Retain(keep map[string]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range c.entries {
		if !keep[id] {
			delete(c.entries, id)
		}
	}
}

// Len reports the number of cached details.
func (c *DetailCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
