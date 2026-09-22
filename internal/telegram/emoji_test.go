package telegram

import (
	"testing"

	"github.com/chithihuynh/tfrNotification/internal/faa"
)

func TestEmojiFor(t *testing.T) {
	cases := []struct {
		name string
		tfr  *faa.TFR
		want string
	}{
		{
			name: "wildfire by CFR cite",
			tfr:  &faa.TFR{Type: "HAZARDS", CFR: "91.137(a)(1)", Description: "15NM W of Fort Collins, CO"},
			want: EmojiFire,
		},
		{
			name: "wildfire by keyword",
			tfr:  &faa.TFR{Type: "HAZARDS", Description: "FIRE FIGHTING OPERATIONS near Boulder"},
			want: EmojiFire,
		},
		{
			name: "wildfire keyword is case-insensitive",
			tfr:  &faa.TFR{Type: "hazards", Description: "Wildfire suppression"},
			want: EmojiFire,
		},
		{
			name: "stadium",
			tfr:  &faa.TFR{Type: "SECURITY", CFR: "99.7", Description: "Folsom Field Stadium, Boulder, CO"},
			want: EmojiSports,
		},
		{
			name: "sporting event by type",
			tfr:  &faa.TFR{Type: "AIR SHOWS/SPORTS", Description: "Mile High, Denver"},
			want: EmojiSports,
		},
		{
			name: "game keyword",
			tfr:  &faa.TFR{Type: "SPECIAL", Description: "Championship game, Denver CO"},
			want: EmojiSports,
		},
		{
			name: "space operations",
			tfr:  &faa.TFR{Type: "SPACE OPERATIONS", Description: "Launch window"},
			want: EmojiSpace,
		},
		{
			name: "security",
			tfr:  &faa.TFR{Type: "SECURITY", Description: "Restricted area, Denver"},
			want: EmojiSecurity,
		},
		{
			name: "VIP",
			tfr:  &faa.TFR{Type: "VIP", CFR: "91.141", Description: "Middleburg, VA"},
			want: EmojiSecurity,
		},
		{
			name: "air show",
			tfr:  &faa.TFR{Type: "AIR SHOWS/SPORTS", Description: "Aerial demonstration over Pueblo"},
			want: EmojiAirShow,
		},
		{
			name: "other hazard",
			tfr:  &faa.TFR{Type: "HAZARDS", CFR: "91.138", Description: "Chemical spill near Greeley"},
			want: EmojiHazard,
		},
		{
			name: "unknown type falls back to the default",
			tfr:  &faa.TFR{Type: "SOMETHING ENTIRELY NEW", Description: "Who knows"},
			want: EmojiDefault,
		},
		{
			name: "empty TFR falls back to the default",
			tfr:  &faa.TFR{},
			want: EmojiDefault,
		},
		{
			name: "nil TFR falls back to the default",
			tfr:  nil,
			want: EmojiDefault,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := EmojiFor(tc.tfr); got != tc.want {
				t.Errorf("EmojiFor = %q, want %q (category %q)", got, tc.want, CategoryName(tc.tfr))
			}
		})
	}
}

// Precedence is the part of the table most likely to regress, so pin it.
func TestEmojiPrecedence(t *testing.T) {
	// The FAA files both air shows and sports under one type; only the
	// description separates them, and sports must win when both could match.
	both := &faa.TFR{Type: "AIR SHOWS/SPORTS", Description: "Air show and football game at the stadium"}
	if got := EmojiFor(both); got != EmojiSports {
		t.Errorf("sports must take precedence over air shows, got %q", got)
	}

	// A wildfire is a hazard, but it must get the fire emoji, not the generic one.
	fire := &faa.TFR{Type: "HAZARDS", CFR: "91.137(a)(1)", Description: "fire"}
	if got := EmojiFor(fire); got != EmojiFire {
		t.Errorf("fire must take precedence over generic hazards, got %q", got)
	}
}

// Every rule in the table must be reachable, or it is dead code pretending to
// be behaviour.
func TestEveryEmojiRuleIsReachable(t *testing.T) {
	samples := []*faa.TFR{
		{Type: "HAZARDS", CFR: "91.137(a)(1)", Description: "fire"},
		{Type: "SECURITY", Description: "stadium"},
		{Type: "SPACE OPERATIONS", Description: "launch"},
		{Type: "VIP", Description: "movement"},
		{Type: "AIR SHOWS", Description: "aerial demonstration"},
		{Type: "HAZARDS", Description: "chemical"},
	}
	hit := map[string]bool{}
	for _, s := range samples {
		hit[CategoryName(s)] = true
	}
	for _, r := range emojiRules {
		if !hit[r.Name] {
			t.Errorf("no sample reaches the %q rule", r.Name)
		}
	}
}

func TestTypeLabel(t *testing.T) {
	cases := []struct {
		tfr  *faa.TFR
		want string
	}{
		{&faa.TFR{Type: "HAZARDS", CFR: "91.137(a)(1)"}, "Hazards (Wildfire, 91.137)"},
		{&faa.TFR{Type: "VIP", CFR: "91.141"}, "VIP (VIP Movement, 91.141)"},
		{&faa.TFR{Type: "SPACE OPERATIONS", CFR: "91.143"}, "Space Operations (Space Operations, 91.143)"},
		{&faa.TFR{Type: "SECURITY", CFR: ""}, "Security"},
		{&faa.TFR{Type: "UAS PUBLIC GATHERING", CFR: ""}, "UAS Public Gathering"},
		{&faa.TFR{Type: "", CFR: ""}, "Temporary Flight Restriction"},
		{nil, "Unknown"},
	}
	for _, tc := range cases {
		if got := TypeLabel(tc.tfr); got != tc.want {
			t.Errorf("TypeLabel(%+v) = %q, want %q", tc.tfr, got, tc.want)
		}
	}
}
