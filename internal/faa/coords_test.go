package faa

import (
	"math"
	"testing"
)

func TestParseCoord(t *testing.T) {
	const tol = 1e-6

	cases := []struct {
		name string
		in   string
		want float64
	}{
		// Decimal degrees with a hemisphere suffix: what the live feed serves.
		{"decimal north", "39.04813392N", 39.04813392},
		{"decimal west", "077.75583333W", -77.75583333},
		{"decimal south", "26.03901365S", -26.03901365},
		{"decimal east", "097.15583333E", 97.15583333},
		{"short decimal", "39.7N", 39.7},
		{"short decimal west", "104.9W", -104.9},

		// DDMMSS, the other form the FAA uses (and the one in txtDescrUSNS).
		{"DDMMSS lat", "385753N", 38 + 57.0/60 + 53.0/3600},
		{"DDDMMSS lon", "0774521W", -(77 + 45.0/60 + 21.0/3600)},

		// DDMM and DDMM.mm.
		{"DDMM lat", "3857N", 38 + 57.0/60},
		{"DDMM.mm lat", "3857.53N", 38 + 57.53/60},

		// Whole degrees, and explicit signs instead of hemispheres.
		{"whole degrees", "39N", 39},
		{"negative sign", "-105.25", -105.25},
		{"positive sign", "+40.5", 40.5},
		{"prefix hemisphere", "W105.25", -105.25},

		// Zero must survive sign handling.
		{"zero", "0.0N", 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseCoord(tc.in)
			if err != nil {
				t.Fatalf("ParseCoord(%q) returned error: %v", tc.in, err)
			}
			if math.Abs(got-tc.want) > tol {
				t.Errorf("ParseCoord(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseCoordErrors(t *testing.T) {
	bad := []struct {
		name string
		in   string
	}{
		{"empty", ""},
		{"hemisphere only", "N"},
		{"letters", "abcN"},
		{"embedded letter", "39.0x4N"},
		{"minutes out of range", "3975N"},   // 75 minutes
		{"seconds out of range", "385799N"}, // 99 seconds
		{"too many digits", "12345678N"},
		{"out of range", "999N"},
	}

	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := ParseCoord(tc.in); err == nil {
				t.Errorf("ParseCoord(%q) = %v, want an error", tc.in, got)
			}
		})
	}
}

// The DDMMSS coordinate quoted in the real 6/4614 NOTAM text must agree with
// the decimal-degree coordinate in the same document's XML, to within the
// rounding the DDMMSS form implies.
func TestParseCoordFormsAgree(t *testing.T) {
	dms, err := ParseCoord("385753N")
	if err != nil {
		t.Fatal(err)
	}
	dec, err := ParseCoord("38.96472222N")
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(dms-dec) > 0.0001 {
		t.Errorf("DDMMSS %v and decimal %v disagree by more than a rounding step", dms, dec)
	}
}
