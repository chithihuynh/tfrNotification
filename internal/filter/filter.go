// Package filter decides which TFRs are worth notifying a Front Range audience about.
package filter

import (
	"context"
	"fmt"
	"strings"

	"github.com/chithihuynh/tfrNotification/internal/config"
	"github.com/chithihuynh/tfrNotification/internal/faa"
	"github.com/chithihuynh/tfrNotification/internal/geo"
)

// TargetState is the state the simple fallback mode matches on.
const TargetState = "CO"

// CandidateStates are the states whose TFRs get their geometry fetched.
//
// The list endpoint's `state` field is where the NOTAM was FILED, not everywhere
// the restriction reaches. A fire TFR filed in Wyoming can easily extend south
// into northern Colorado, so pre-filtering on state == "CO" would silently drop
// real Front Range restrictions. We therefore fetch details for Colorado and
// every state bordering it and let the geometry decide.
var CandidateStates = map[string]bool{
	"CO": true,
	"WY": true,
	"NE": true,
	"KS": true,
	"OK": true,
	"NM": true,
	"UT": true,
	"AZ": true,
}

// CandidateFacilities are ARTCCs whose airspace covers the Front Range. ZDV
// (Denver Center) files TFRs across its whole area regardless of state, so a
// ZDV entry is always worth a detail fetch.
var CandidateFacilities = map[string]bool{
	"ZDV": true,
}

// IsCandidate reports whether a list entry is worth spending a detail fetch on.
// It is deliberately generous: a false positive costs one HTTP request, while a
// false negative means a missed TFR.
func IsCandidate(e faa.ListEntry) bool {
	if CandidateStates[strings.ToUpper(strings.TrimSpace(e.State))] {
		return true
	}
	if CandidateFacilities[strings.ToUpper(strings.TrimSpace(e.Facility))] {
		return true
	}
	return false
}

// Candidates returns the subset of entries worth fetching details for.
func Candidates(entries []faa.ListEntry) []faa.ListEntry {
	out := make([]faa.ListEntry, 0, len(entries))
	for _, e := range entries {
		if IsCandidate(e) {
			out = append(out, e)
		}
	}
	return out
}

// Match is one TFR that passed the filter.
type Match struct {
	Entry faa.ListEntry
	TFR   *faa.TFR
	// Reason explains why it matched, for logs.
	Reason string
}

// Filter applies a FILTER_MODE to candidate TFRs.
type Filter struct {
	Mode   config.FilterMode
	Region *geo.Region // required for front_range mode, unused for state mode
	Cache  *faa.DetailCache
}

// New builds a Filter. Region may be nil in state mode.
func New(mode config.FilterMode, region *geo.Region, cache *faa.DetailCache) (*Filter, error) {
	if mode == config.FilterFrontRange && region == nil {
		return nil, fmt.Errorf("front_range mode requires a region")
	}
	if cache == nil {
		return nil, fmt.Errorf("filter requires a detail cache")
	}
	return &Filter{Mode: mode, Region: region, Cache: cache}, nil
}

// MatchesState is the simple fallback: the list entry's filed state is Colorado.
// It needs no geometry, which is what makes it a usable fallback when the region
// file is missing or the geometry parser is in doubt.
func MatchesState(e faa.ListEntry) bool {
	return strings.EqualFold(strings.TrimSpace(e.State), TargetState)
}

// Result is the outcome of filtering one poll's worth of list entries.
type Result struct {
	// Matches are the TFRs that should have a lifecycle workflow.
	Matches []Match
	// SeenIDs is every NOTAM id present in the list this poll, matched or not.
	// The poller uses it to detect removals.
	SeenIDs []string
	// Errors are per-NOTAM failures that did not abort the whole poll. A TFR
	// whose detail failed to fetch or parse is skipped this round and retried
	// on the next one rather than failing the poll for everything else.
	Errors []error
}

// Apply fetches details for candidates and returns those overlapping the region.
//
// Detail fetches go through the cache, so a NOTAM's XML is retrieved once and
// then reused across polls until its list entry changes.
func (f *Filter) Apply(ctx context.Context, entries []faa.ListEntry) (*Result, error) {
	res := &Result{SeenIDs: make([]string, 0, len(entries))}
	keep := make(map[string]bool, len(entries))

	for _, e := range entries {
		if e.NotamID == "" {
			continue
		}
		res.SeenIDs = append(res.SeenIDs, e.NotamID)
		keep[e.NotamID] = true
	}

	for _, e := range entries {
		if e.NotamID == "" {
			continue
		}

		// State mode never needs geometry, so it never fetches a detail.
		if f.Mode == config.FilterState {
			if !MatchesState(e) {
				continue
			}
			tfr, err := f.Cache.Get(ctx, e)
			if err != nil {
				res.Errors = append(res.Errors, fmt.Errorf("detail for %s: %w", e.NotamID, err))
				continue
			}
			res.Matches = append(res.Matches, Match{Entry: e, TFR: tfr, Reason: "state == CO"})
			continue
		}

		// front_range mode: narrow by state/facility, then decide on geometry.
		if !IsCandidate(e) {
			continue
		}
		tfr, err := f.Cache.Get(ctx, e)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Errorf("detail for %s: %w", e.NotamID, err))
			continue
		}
		if !f.Region.OverlapsTFR(tfr) {
			continue
		}
		reason := fmt.Sprintf("geometry overlaps %s", f.Region.Name())
		if f.Region.BufferNM > 0 {
			reason += fmt.Sprintf(" (buffer %.1f NM)", f.Region.BufferNM)
		}
		res.Matches = append(res.Matches, Match{Entry: e, TFR: tfr, Reason: reason})
	}

	// Drop details for NOTAMs that have left the list so the cache does not grow
	// without bound over a long-running worker.
	f.Cache.Retain(keep)

	return res, nil
}

// StillMatches re-checks an already-known TFR after a modification. A TFR whose
// amended geometry no longer reaches the region should be closed out rather than
// kept alive.
func (f *Filter) StillMatches(t *faa.TFR) bool {
	if t == nil {
		return false
	}
	if f.Mode == config.FilterState {
		return strings.EqualFold(strings.TrimSpace(t.State), TargetState)
	}
	return f.Region.OverlapsTFR(t)
}
