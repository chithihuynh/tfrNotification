package faa

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestScratch is a scratchpad. Edit it freely to poke at the parser and see
// what comes out — it asserts almost nothing on purpose.
//
//	go test -v ./internal/faa/ -run TestScratch
//
// Note this file says `package faa`, not `package faa_test`. That means it is
// *inside* the package, so it calls ParseDetail directly with no `faa.` prefix
// and can reach unexported things too. Tests in Go usually live inside the
// package they test, for exactly that reason.
func TestScratch(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "detail_6_5678_wildfire.xml"))
	if err != nil {
		t.Fatal(err)
	}

	tfr, err := ParseDetail(data, ListEntry{
		NotamID:     "6/5678",
		Type:        "HAZARDS",
		Facility:    "ZDV",
		State:       "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	})
	if err != nil {
		t.Fatal(err)
	}

	// --- 1. The whole struct, readably -------------------------------------
	// This is also exactly what Temporal would store in workflow history,
	// because it serialises with the same json tags.
	b, _ := json.MarshalIndent(tfr, "", "  ")
	t.Logf("the parsed TFR as JSON:\n%s", b)

	// --- 2. Individual fields ----------------------------------------------
	t.Logf("NotamID     = %s", tfr.NotamID)
	t.Logf("CFR         = %s", tfr.CFR)
	t.Logf("City/State  = %s, %s", tfr.City, tfr.State)
	t.Logf("Start       = %s", tfr.Start)
	t.Logf("HasEnd      = %v", tfr.HasEnd()) // false: no dateExpire in this NOTAM
	t.Logf("Fingerprint = %s", tfr.Fingerprint())

	// --- 3. Nested data -----------------------------------------------------
	for i, a := range tfr.Areas {
		t.Logf("area %d: %q  %s to %s", i, a.Name, a.Lower, a.Upper)
	}
	for i, s := range tfr.AllShapes() {
		t.Logf("shape %d: kind=%s center=(lon %.4f, lat %.4f) radius=%.1f NM",
			i, s.Kind, s.Center.Lon(), s.Center.Lat(), s.RadiusNM)
	}

	// --- 4. %+v, for comparison --------------------------------------------
	// Fine for small structs, unreadable for nested ones. Compare with the
	// JSON above. Note that pointers print as addresses, not contents.
	t.Logf("with %%+v:\n%+v", tfr)
}

// TestScratchList shows the other half: decoding the list endpoint's JSON.
//
//	go test -v ./internal/faa/ -run TestScratchList
func TestScratchList(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "list_sample.json"))
	if err != nil {
		t.Fatal(err)
	}

	var entries []ListEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}

	t.Logf("%d entries", len(entries))
	for _, e := range entries {
		t.Logf("%-8s %-22s %-3s %s", e.NotamID, e.Type, e.State, e.Description)
	}

	// Structs small enough to fit on a line read fine with %+v.
	t.Logf("first entry: %+v", entries[0])
}
