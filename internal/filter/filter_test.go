package filter

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/chithihuynh/tfrNotification/internal/config"
	"github.com/chithihuynh/tfrNotification/internal/faa"
	"github.com/chithihuynh/tfrNotification/internal/geo"
)

// fixtureFetcher serves detail documents from testdata and records which NOTAMs
// were actually fetched, so tests can assert that distant TFRs are never touched.
type fixtureFetcher struct {
	mu      sync.Mutex
	files   map[string]string // notam id -> fixture filename
	fetched []string
	fail    map[string]error
}

func newFetcher() *fixtureFetcher {
	return &fixtureFetcher{
		files: map[string]string{
			"6/4614": "detail_6_4614.xml",
			"6/5678": "detail_6_5678_wildfire.xml",
			"6/1234": "detail_6_1234_football.xml",
			"6/4106": "detail_6_4106_wyoming.xml",
			"6/9001": "detail_6_9001_grandjunction.xml",
			"6/9003": "detail_6_9003_polygon.xml",
			"6/9100": "detail_6_9100_florida.xml",
		},
		fail: map[string]error{},
	}
}

func (f *fixtureFetcher) FetchDetail(_ context.Context, e faa.ListEntry) (*faa.TFR, error) {
	f.mu.Lock()
	f.fetched = append(f.fetched, e.NotamID)
	err := f.fail[e.NotamID]
	name, ok := f.files[e.NotamID]
	f.mu.Unlock()

	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("no fixture for %s", e.NotamID)
	}
	data, rerr := os.ReadFile(filepath.Join("..", "faa", "testdata", name))
	if rerr != nil {
		return nil, rerr
	}
	return faa.ParseDetail(data, e)
}

func (f *fixtureFetcher) fetchedIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.fetched))
	copy(out, f.fetched)
	return out
}

func (f *fixtureFetcher) didFetch(id string) bool {
	for _, got := range f.fetchedIDs() {
		if got == id {
			return true
		}
	}
	return false
}

func loadRegion(t *testing.T, bufferNM float64) *geo.Region {
	t.Helper()
	r, err := geo.LoadRegion(filepath.Join("..", "..", "configs", "front_range.geojson"), bufferNM)
	if err != nil {
		t.Fatalf("LoadRegion: %v", err)
	}
	return r
}

func listFixture(t *testing.T) []faa.ListEntry {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "faa", "testdata", "list_sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	var entries []faa.ListEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	return entries
}

// testEntries is the working set used by most tests: one Front Range wildfire,
// one Boulder stadium TFR, one Wyoming TFR bleeding over the border, one
// Colorado TFR on the western slope, and one in Florida.
func testEntries() []faa.ListEntry {
	return []faa.ListEntry{
		{NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
			Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC"},
		{NotamID: "6/1234", Type: "SECURITY", Facility: "ZDV", State: "CO",
			Description: "Folsom Field Stadium, Boulder, CO, Saturday, October 3, 2026 UTC"},
		{NotamID: "6/4106", Type: "HAZARDS", Facility: "ZDV", State: "WY",
			Description: "16NM SW WHEATLAND, WY, Monday, September 21, 2026 UTC"},
		{NotamID: "6/9001", Type: "HAZARDS", Facility: "ZDV", State: "CO",
			Description: "GRAND JUNCTION, CO, Monday, September 21, 2026 UTC"},
		{NotamID: "6/9100", Type: "SECURITY", Facility: "ZMA", State: "FL",
			Description: "ORLANDO, FL, Saturday, September 26, 2026 UTC"},
	}
}

func newFilter(t *testing.T, mode config.FilterMode, bufferNM float64) (*Filter, *fixtureFetcher) {
	t.Helper()
	fetcher := newFetcher()
	cache := faa.NewDetailCache(fetcher, faa.DefaultCacheTTL)

	var region *geo.Region
	if mode == config.FilterFrontRange {
		region = loadRegion(t, bufferNM)
	}
	f, err := New(mode, region, cache)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return f, fetcher
}

func matchedIDs(res *Result) []string {
	out := make([]string, 0, len(res.Matches))
	for _, m := range res.Matches {
		out = append(out, m.Entry.NotamID)
	}
	return out
}

func hasID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func TestIsCandidate(t *testing.T) {
	cases := []struct {
		name  string
		entry faa.ListEntry
		want  bool
	}{
		{"Colorado", faa.ListEntry{State: "CO", Facility: "ZDV"}, true},
		{"Wyoming neighbour", faa.ListEntry{State: "WY", Facility: "ZDV"}, true},
		{"Kansas neighbour", faa.ListEntry{State: "KS", Facility: "ZKC"}, true},
		{"New Mexico neighbour", faa.ListEntry{State: "NM", Facility: "ZAB"}, true},
		{"ZDV in a far state", faa.ListEntry{State: "SD", Facility: "ZDV"}, true},
		{"Florida", faa.ListEntry{State: "FL", Facility: "ZMA"}, false},
		{"Virginia", faa.ListEntry{State: "VA", Facility: "ZDC"}, false},
		{"lowercase state", faa.ListEntry{State: "co", Facility: "ZDV"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsCandidate(tc.entry); got != tc.want {
				t.Errorf("IsCandidate(%+v) = %v, want %v", tc.entry, got, tc.want)
			}
		})
	}
}

func TestFrontRangeMode(t *testing.T) {
	f, fetcher := newFilter(t, config.FilterFrontRange, 0)

	res, err := f.Apply(context.Background(), testEntries())
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	ids := matchedIDs(res)

	if !hasID(ids, "6/5678") {
		t.Error("the Fort Collins wildfire must match in front_range mode")
	}
	if !hasID(ids, "6/1234") {
		t.Error("the Boulder stadium TFR must match in front_range mode")
	}
	// The whole point of the geometry check: a WY-filed TFR reaching into
	// northern Colorado is included.
	if !hasID(ids, "6/4106") {
		t.Error("the Wyoming TFR bleeding into Colorado must match in front_range mode")
	}
	// A Colorado TFR on the western slope is not a Front Range concern.
	if hasID(ids, "6/9001") {
		t.Error("the Grand Junction TFR must NOT match in front_range mode")
	}
	if hasID(ids, "6/9100") {
		t.Error("the Florida TFR must never match")
	}

	// The Florida TFR is not a candidate, so its detail is never fetched.
	if fetcher.didFetch("6/9100") {
		t.Error("a distant-state TFR must never have its detail fetched")
	}
	// The Wyoming one IS fetched, because state alone cannot answer the question.
	if !fetcher.didFetch("6/4106") {
		t.Error("a neighbouring-state TFR must have its detail fetched")
	}

	if len(res.SeenIDs) != len(testEntries()) {
		t.Errorf("SeenIDs has %d entries, want %d (every list entry, matched or not)",
			len(res.SeenIDs), len(testEntries()))
	}
}

func TestStateMode(t *testing.T) {
	f, fetcher := newFilter(t, config.FilterState, 0)

	res, err := f.Apply(context.Background(), testEntries())
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	ids := matchedIDs(res)

	if !hasID(ids, "6/5678") {
		t.Error("the Fort Collins wildfire must match in state mode")
	}
	// State mode is blind to geometry, so the western-slope TFR is included...
	if !hasID(ids, "6/9001") {
		t.Error("the Grand Junction TFR must match in state mode (state == CO)")
	}
	// ...and the Wyoming one is excluded, which is exactly the weakness that
	// front_range mode exists to fix.
	if hasID(ids, "6/4106") {
		t.Error("the Wyoming TFR must NOT match in state mode")
	}
	if hasID(ids, "6/9100") {
		t.Error("the Florida TFR must never match")
	}

	if fetcher.didFetch("6/4106") {
		t.Error("state mode should not fetch details for non-CO TFRs")
	}
}

// The wildfire fixture is the one TFR that must match in BOTH modes.
func TestWildfireMatchesBothModes(t *testing.T) {
	for _, mode := range []config.FilterMode{config.FilterFrontRange, config.FilterState} {
		t.Run(string(mode), func(t *testing.T) {
			f, _ := newFilter(t, mode, 0)
			res, err := f.Apply(context.Background(), testEntries())
			if err != nil {
				t.Fatal(err)
			}
			if !hasID(matchedIDs(res), "6/5678") {
				t.Errorf("the wildfire must match in %s mode", mode)
			}
		})
	}
}

func TestPolygonCrossingMatches(t *testing.T) {
	f, _ := newFilter(t, config.FilterFrontRange, 0)
	entries := []faa.ListEntry{
		{NotamID: "6/9003", Type: "SPECIAL", Facility: "ZDV", State: "CO",
			Description: "DENVER, CO, Wednesday, September 23, 2026 UTC"},
	}
	res, err := f.Apply(context.Background(), entries)
	if err != nil {
		t.Fatal(err)
	}
	if !hasID(matchedIDs(res), "6/9003") {
		t.Error("a polygon crossing the region boundary must match")
	}
}

// The detail cache must collapse repeated polls into a single fetch per NOTAM.
func TestDetailsFetchedOncePerPoll(t *testing.T) {
	f, fetcher := newFilter(t, config.FilterFrontRange, 0)
	entries := testEntries()

	for i := 0; i < 3; i++ {
		if _, err := f.Apply(context.Background(), entries); err != nil {
			t.Fatalf("poll %d: %v", i, err)
		}
	}

	counts := map[string]int{}
	for _, id := range fetcher.fetchedIDs() {
		counts[id]++
	}
	for id, n := range counts {
		if n != 1 {
			t.Errorf("NOTAM %s was fetched %d times across 3 identical polls, want 1", id, n)
		}
	}
}

// A changed list entry is the only signal the index gives that a NOTAM was
// amended, so it must invalidate the cached detail.
func TestChangedListEntryRefetches(t *testing.T) {
	f, fetcher := newFilter(t, config.FilterFrontRange, 0)

	entries := testEntries()
	if _, err := f.Apply(context.Background(), entries); err != nil {
		t.Fatal(err)
	}

	before := len(fetcher.fetchedIDs())

	// Same NOTAM id, different description: an amendment.
	entries[0].Description = "20NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC"
	if _, err := f.Apply(context.Background(), entries); err != nil {
		t.Fatal(err)
	}

	after := len(fetcher.fetchedIDs())
	if after != before+1 {
		t.Errorf("a changed list entry caused %d extra fetches, want exactly 1", after-before)
	}
}

// One bad detail document must not sink the whole poll.
func TestSoftErrorsDoNotAbortPoll(t *testing.T) {
	f, fetcher := newFilter(t, config.FilterFrontRange, 0)
	fetcher.fail["6/1234"] = fmt.Errorf("simulated network failure")

	res, err := f.Apply(context.Background(), testEntries())
	if err != nil {
		t.Fatalf("Apply should not fail because one detail failed: %v", err)
	}
	if len(res.Errors) != 1 {
		t.Errorf("got %d soft errors, want 1", len(res.Errors))
	}
	if !hasID(matchedIDs(res), "6/5678") {
		t.Error("the other TFRs must still be matched")
	}
}

// Entries that leave the list must have their cached details dropped.
func TestCacheIsPruned(t *testing.T) {
	fetcher := newFetcher()
	cache := faa.NewDetailCache(fetcher, faa.DefaultCacheTTL)
	f, err := New(config.FilterFrontRange, loadRegion(t, 0), cache)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := f.Apply(context.Background(), testEntries()); err != nil {
		t.Fatal(err)
	}
	if cache.Len() == 0 {
		t.Fatal("expected some cached details after the first poll")
	}

	// An empty list means everything was removed.
	if _, err := f.Apply(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if cache.Len() != 0 {
		t.Errorf("cache still holds %d entries after every NOTAM left the list", cache.Len())
	}
}

func TestStillMatches(t *testing.T) {
	f, _ := newFilter(t, config.FilterFrontRange, 0)

	inRegion := &faa.TFR{State: "CO", Areas: []faa.Area{{Shapes: []faa.Shape{
		{Kind: faa.ShapeCircle, Center: [2]float64{-104.99, 39.739}, RadiusNM: 3},
	}}}}
	outOfRegion := &faa.TFR{State: "CO", Areas: []faa.Area{{Shapes: []faa.Shape{
		{Kind: faa.ShapeCircle, Center: [2]float64{-108.55, 39.06}, RadiusNM: 3},
	}}}}

	if !f.StillMatches(inRegion) {
		t.Error("a TFR over Denver still matches front_range")
	}
	if f.StillMatches(outOfRegion) {
		t.Error("a TFR over Grand Junction no longer matches front_range")
	}
	if f.StillMatches(nil) {
		t.Error("StillMatches(nil) must be false")
	}

	sf, _ := newFilter(t, config.FilterState, 0)
	if !sf.StillMatches(outOfRegion) {
		t.Error("state mode only cares about the state, so this still matches")
	}
}

func TestNewFilterValidation(t *testing.T) {
	cache := faa.NewDetailCache(newFetcher(), faa.DefaultCacheTTL)
	if _, err := New(config.FilterFrontRange, nil, cache); err == nil {
		t.Error("front_range mode without a region must be rejected")
	}
	if _, err := New(config.FilterState, nil, nil); err == nil {
		t.Error("a filter without a cache must be rejected")
	}
	if _, err := New(config.FilterState, nil, cache); err != nil {
		t.Errorf("state mode without a region is valid: %v", err)
	}
}

// The captured list response should survive candidate selection unchanged in
// shape: only CO/neighbour/ZDV entries come through.
func TestCandidatesOnRealList(t *testing.T) {
	entries := listFixture(t)
	cands := Candidates(entries)

	for _, c := range cands {
		if !IsCandidate(c) {
			t.Errorf("Candidates returned a non-candidate: %+v", c)
		}
	}
	for _, e := range entries {
		if e.State == "VA" || e.State == "TX" || e.State == "FL" {
			if hasID(idsOf(cands), e.NotamID) {
				t.Errorf("%s (%s) should not be a candidate", e.NotamID, e.State)
			}
		}
	}
	if !hasID(idsOf(cands), "6/2710") {
		t.Error("the Colorado entry must be a candidate")
	}
	if !hasID(idsOf(cands), "6/4106") {
		t.Error("the Wyoming entry must be a candidate")
	}
}

func idsOf(entries []faa.ListEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.NotamID)
	}
	return out
}
