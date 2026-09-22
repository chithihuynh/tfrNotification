package telegram

import (
	"strings"

	"github.com/chithihuynh/tfrNotification/internal/faa"
)

// Emoji constants, named so the mapping table reads as intent rather than glyphs.
const (
	EmojiFire     = "🔥"
	EmojiSports   = "🏈"
	EmojiSpace    = "🚀"
	EmojiSecurity = "🛡️"
	EmojiAirShow  = "🛩️"
	EmojiHazard   = "⛔"
	EmojiDefault  = "✈️"
)

// emojiRule is one row of the category table. The first rule whose match
// function returns true wins, so order encodes precedence.
type emojiRule struct {
	Name  string
	Emoji string
	Match func(c category) bool
}

// category is the normalised input to the rules: everything lower-cased once so
// individual rules do not each have to remember to fold case.
//
// Desc deliberately excludes Type. Folding the type into the searched text
// looks harmless but breaks the combined category: "AIR SHOWS/SPORTS" contains
// the substring "sport", so every air show would match the sporting-event rule
// on its type and the air-show rule could never be reached.
type category struct {
	Type string // FAA list type, e.g. "hazards", "air shows/sports"
	CFR  string // regulation cite, e.g. "91.137(a)(1)"
	Desc string // description + city ONLY, never the type
}

// airShowWords appear in the description of an aerial demonstration.
var airShowWords = []string{"air show", "airshow", "aerial demonstration", "aerobatic"}

// sportsWords appear in the description of a sporting event.
var sportsWords = []string{"stadium", "sport", "game", "football", "speedway", "racetrack"}

// emojiRules is the single source of truth for category emoji.
//
// Precedence matters in two places:
//   - fire is checked before generic hazards, so a wildfire gets 🔥 not ⛔
//   - sports is checked before air shows, because the FAA files both under the
//     single type "AIR SHOWS/SPORTS" and only the description tells them apart
//
// That second point is why the sporting-event rule cannot simply match on the
// type: for the combined category the description is the only evidence, so the
// type-based fallback applies only when the description does not point the
// other way. A combined-type TFR with no disambiguating description is treated
// as a sporting event, which is much the commoner case on the Front Range.
var emojiRules = []emojiRule{
	{
		Name:  "wildfire",
		Emoji: EmojiFire,
		Match: func(c category) bool {
			if strings.Contains(c.CFR, "91.137") {
				return true
			}
			return strings.Contains(c.Type, "hazard") && containsAny(c.Desc, "fire", "wildfire", "burn")
		},
	},
	{
		Name:  "sporting event",
		Emoji: EmojiSports,
		Match: func(c category) bool {
			if containsAny(c.Desc, sportsWords...) {
				return true
			}
			// Type-based fallback, yielded to an explicit air-show description.
			return strings.Contains(c.Type, "sport") && !containsAny(c.Desc, airShowWords...)
		},
	},
	{
		Name:  "space operations",
		Emoji: EmojiSpace,
		Match: func(c category) bool {
			return strings.Contains(c.Type, "space") ||
				containsAny(c.Desc, "space operations", "launch", "reentry", "re-entry")
		},
	},
	{
		Name:  "security or VIP",
		Emoji: EmojiSecurity,
		Match: func(c category) bool {
			return containsAny(c.Type, "security", "vip") ||
				strings.Contains(c.CFR, "91.141") ||
				strings.Contains(c.CFR, "99.7")
		},
	},
	{
		Name:  "air show",
		Emoji: EmojiAirShow,
		Match: func(c category) bool {
			return containsAny(c.Type, "air show", "airshow") ||
				containsAny(c.Desc, airShowWords...)
		},
	},
	{
		Name:  "other hazard",
		Emoji: EmojiHazard,
		Match: func(c category) bool {
			return strings.Contains(c.Type, "hazard")
		},
	},
}

// EmojiFor picks the leading category emoji for a TFR. It never fails: a TFR
// matching no rule gets the generic aircraft glyph.
func EmojiFor(t *faa.TFR) string {
	e, _ := classify(t)
	return e
}

// CategoryName returns the human-readable rule name that matched, for logs and
// for the "Type:" line of a message.
func CategoryName(t *faa.TFR) string {
	_, name := classify(t)
	return name
}

func classify(t *faa.TFR) (emoji, name string) {
	if t == nil {
		return EmojiDefault, "unknown"
	}
	c := category{
		Type: strings.ToLower(t.Type),
		CFR:  strings.ToLower(t.CFR),
		Desc: strings.ToLower(t.Description + " " + t.City),
	}
	for _, r := range emojiRules {
		if r.Match(c) {
			return r.Emoji, r.Name
		}
	}
	return EmojiDefault, "other"
}

func containsAny(haystack string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

// TypeLabel renders the "Type:" line: the FAA category, plus the CFR cite when
// it adds information a reader would act on.
func TypeLabel(t *faa.TFR) string {
	if t == nil {
		return "Unknown"
	}
	label := strings.TrimSpace(t.Type)
	if label == "" {
		label = "Temporary Flight Restriction"
	} else {
		label = titleish(label)
	}

	switch {
	case strings.Contains(t.CFR, "91.137"):
		return "Hazards (Wildfire, 91.137)"
	case strings.Contains(t.CFR, "91.138"):
		return label + " (National Disaster, 91.138)"
	case strings.Contains(t.CFR, "91.141"):
		return label + " (VIP Movement, 91.141)"
	case strings.Contains(t.CFR, "91.143"):
		return label + " (Space Operations, 91.143)"
	case strings.Contains(t.CFR, "91.145"):
		return label + " (Aerial Demonstration, 91.145)"
	case t.CFR != "":
		return label + " (" + t.CFR + ")"
	}
	return label
}

// titleish converts the feed's SHOUTING category names into readable ones while
// leaving already-mixed-case values alone.
func titleish(s string) string {
	if s != strings.ToUpper(s) {
		return s
	}
	words := strings.Fields(strings.ToLower(s))
	for i, w := range words {
		// Keep short all-caps tokens like UAS and VIP as-is.
		if up := strings.ToUpper(w); len(up) <= 3 && isAcronym(up) {
			words[i] = up
			continue
		}
		r := []rune(w)
		r[0] = []rune(strings.ToUpper(string(r[0])))[0]
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

var acronyms = map[string]bool{"UAS": true, "VIP": true, "TFR": true, "FAA": true, "ATC": true}

func isAcronym(s string) bool { return acronyms[s] }
