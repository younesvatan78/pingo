package main

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func TestFitTipStaysWithinWindowsLimit(t *testing.T) {
	for _, s := range []string{
		strings.Repeat("a", 300),
		strings.Repeat("😀", 100), // two UTF-16 units each
		"Pingo: connected\nGermany",
	} {
		got := fitTip(s)
		if n := len(utf16.Encode([]rune(got))); n > 127 {
			t.Errorf("fitTip(%.10q...) is %d UTF-16 units, want <= 127", s, n)
		}
	}
	if got := fitTip("short"); got != "short" {
		t.Errorf("fitTip changed a short string: %q", got)
	}
}

func TestPlainNameDropsFlag(t *testing.T) {
	cases := map[string]string{
		"🇩🇪 Server One":               "Server One",
		"Work server":                 "Work server",
		"🇺🇸USA":                       "USA",
		"Home - 🇩🇪 Server One (main)": "Home - Server One (main)",
	}
	for in, want := range cases {
		if got := plainName(in); got != want {
			t.Errorf("plainName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRate(t *testing.T) {
	if got := rate(2.5 * (1 << 20)); got != "2.5 MB/s" {
		t.Errorf("rate = %q", got)
	}
	if got := rate(166 * (1 << 10)); got != "166 KB/s" {
		t.Errorf("rate = %q", got)
	}
}
