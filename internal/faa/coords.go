package faa

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseCoord converts an FAA XNOTAM geoLat/geoLong string to decimal degrees.
//
// The feed is not consistent about format, so this accepts every shape observed
// in live documents, disambiguating by how many digits precede the decimal point:
//
//	"39.04813392N"  -> decimal degrees          -> +39.04813392
//	"077.75583333W" -> decimal degrees          -> -77.75583333
//	"385753N"       -> DDMMSS                   -> +38.964722
//	"0774521W"      -> DDDMMSS                  -> -77.755833
//	"3857.53N"      -> DDMM.mm                  -> +38.9588
//	"39.7N"         -> decimal degrees          -> +39.7
//
// The rule: strip the hemisphere letter, then treat 1-3 integer digits as whole
// degrees, 4-5 as DDMM, and 6-7 as DDMMSS, with any fractional part belonging to
// the finest unit present. Latitudes and longitudes differ only in whether the
// degree field is 2 or 3 digits wide, which the digit count already tells us.
func ParseCoord(s string) (float64, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return 0, fmt.Errorf("empty coordinate")
	}

	sign := 1.0
	// Hemisphere may be a suffix (the FAA's convention) or a prefix.
	switch last := raw[len(raw)-1]; last {
	case 'N', 'n', 'E', 'e':
		raw = raw[:len(raw)-1]
	case 'S', 's', 'W', 'w':
		sign, raw = -1, raw[:len(raw)-1]
	default:
		switch first := raw[0]; first {
		case 'N', 'n', 'E', 'e':
			raw = raw[1:]
		case 'S', 's', 'W', 'w':
			sign, raw = -1, raw[1:]
		case '-':
			sign, raw = -1, raw[1:]
		case '+':
			raw = raw[1:]
		}
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, fmt.Errorf("coordinate %q has no numeric part", s)
	}

	intPart, fracPart := raw, ""
	if i := strings.IndexByte(raw, '.'); i >= 0 {
		intPart, fracPart = raw[:i], raw[i+1:]
	}
	for _, c := range intPart + fracPart {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("coordinate %q contains non-digit %q", s, c)
		}
	}
	if intPart == "" {
		return 0, fmt.Errorf("coordinate %q has no integer part", s)
	}

	frac := 0.0
	if fracPart != "" {
		f, err := strconv.ParseFloat("0."+fracPart, 64)
		if err != nil {
			return 0, fmt.Errorf("coordinate %q: %w", s, err)
		}
		frac = f
	}

	var deg, min, sec float64
	switch n := len(intPart); {
	case n <= 3: // whole (or decimal) degrees
		d, err := strconv.ParseFloat(intPart, 64)
		if err != nil {
			return 0, fmt.Errorf("coordinate %q: %w", s, err)
		}
		deg = d + frac
	case n <= 5: // DDMM / DDDMM
		deg = mustDigits(intPart[:n-2])
		min = mustDigits(intPart[n-2:]) + frac
	case n <= 7: // DDMMSS / DDDMMSS
		deg = mustDigits(intPart[:n-4])
		min = mustDigits(intPart[n-4 : n-2])
		sec = mustDigits(intPart[n-2:]) + frac
	default:
		return 0, fmt.Errorf("coordinate %q has too many digits to interpret", s)
	}

	if min >= 60 || sec >= 60 {
		return 0, fmt.Errorf("coordinate %q has out-of-range minutes/seconds", s)
	}

	val := sign * (deg + min/60 + sec/3600)
	if val < -180 || val > 180 {
		return 0, fmt.Errorf("coordinate %q is out of range: %v", s, val)
	}
	return val, nil
}

// mustDigits parses a run of digits already validated by the caller.
func mustDigits(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f
}
