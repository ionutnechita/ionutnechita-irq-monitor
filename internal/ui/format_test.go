package ui

import (
	"math"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCommaUint(t *testing.T) {
	cases := map[uint64]string{
		0:                    "0",
		7:                    "7",
		999:                  "999",
		1000:                 "1,000",
		12345:                "12,345",
		123456:               "123,456",
		1234567:              "1,234,567",
		1000000:              "1,000,000",
		18446744073709551615: "18,446,744,073,709,551,615",
	}
	for in, want := range cases {
		if got := commaUint(in); got != want {
			t.Errorf("commaUint(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestHumanShort(t *testing.T) {
	cases := map[uint64]string{
		0:       "0",
		138:     "138",
		999:     "999",
		1000:    "1.0k",
		18300:   "18.3k",
		980000:  "980.0k",
		1000000: "1.0M",
		6500000: "6.5M",
		// Values that would round up to "1000.0" move to the next unit.
		999949:    "999.9k",
		999950:    "1.0M",
		999999:    "1.0M",
		999949999: "999.9M",
		999950000: "1.0G",
		// Long-running hosts pass a billion timer interrupts per CPU.
		3104118942:           "3.1G",
		829906306:            "829.9M",
		1234567890123:        "1.2T",
		18446744073709551615: "18.4E",
	}
	for in, want := range cases {
		got := humanShort(in)
		if got != want {
			t.Errorf("humanShort(%d) = %q, want %q", in, got, want)
		}
		if len(got) > 6 {
			t.Errorf("humanShort(%d) = %q does not fit a 7-character cell", in, got)
		}
	}
}

func TestRate(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{-5, "0"},
		{0, "0"},
		{0.04, "0.0"},
		{0.5, "0.5"},
		{1, "1.0"},
		{99.94, "99.9"},
		{100, "100"},
		{980, "980"},
		{1000, "1.0k"},
		{34500, "34.5k"},
		{1e6, "1.00M"},
		{1234567, "1.23M"},
		// Rounding never produces four digits before the decimal point.
		{99.96, "100"},
		{999.4, "999"},
		{999.5, "1.0k"},
		{999949, "999.9k"},
		{999950, "1.00M"},
		// Past 1000M the unit moves on, as in humanShort.
		{999.99e6, "999.99M"},
		{999994999, "999.99M"},
		{999995000, "1.00G"},
		{1e9, "1.00G"},
		{2.5e9, "2.50G"},
		{999994999999, "999.99G"},
		{999995000000, "1.00T"},
		{1e12, "1.00T"},
		{1.5e15, "1.50P"},
		{18.4e18, "18.40E"},
		// Not a rate at all.
		{math.NaN(), "-"},
		{math.Inf(1), "-"},
		{math.Inf(-1), "-"},
	}
	for _, c := range cases {
		got := rate(c.in)
		if got != c.want {
			t.Errorf("rate(%v) = %q, want %q", c.in, got, c.want)
		}
		if len(got) > 7 {
			t.Errorf("rate(%v) = %q does not fit an 8-character column", c.in, got)
		}
	}
}

func TestPad(t *testing.T) {
	if got := padRight("ab", 5); got != "ab   " {
		t.Errorf("padRight = %q", got)
	}
	if got := padLeft("ab", 5); got != "   ab" {
		t.Errorf("padLeft = %q", got)
	}
	// Longer strings are returned whole, never cut.
	if got := padRight("abcdef", 3); got != "abcdef" {
		t.Errorf("padRight long = %q", got)
	}
	if got := padLeft("abcdef", 3); got != "abcdef" {
		t.Errorf("padLeft long = %q", got)
	}
	if padRight("", 0) != "" || padLeft("", 0) != "" {
		t.Error("zero width must give an empty string")
	}
	// Width is counted in characters: a truncated cell ends in a 3-byte
	// ellipsis and must still be padded to the full column.
	if got := padRight("0-35,7…", 10); got != "0-35,7…   " {
		t.Errorf("padRight with ellipsis = %q", got)
	}
	if got := padLeft("µs", 4); got != "  µs" {
		t.Errorf("padLeft multi-byte = %q", got)
	}
}

func TestTrunc(t *testing.T) {
	cases := []struct {
		in   string
		w    int
		want string
	}{
		{"0-35,72-107", 20, "0-35,72-107"},
		{"0-35,72-107", 11, "0-35,72-107"},
		{"0-35,72-107", 8, "0-35,72…"},
		{"abcdef", 2, "a…"},
		{"abcdef", 1, "a"},
		{"abcdef", 0, ""},
		{"abcdef", -3, ""},
		{"", 5, ""},
		// Multi-byte text is cut between characters, never inside one.
		{"ünïcödé-driver", 20, "ünïcödé-driver"},
		{"ünïcödé-driver", 14, "ünïcödé-driver"},
		{"ünïcödé-driver", 6, "ünïcö…"},
		{"ünïcödé-driver", 1, "ü"},
	}
	for _, c := range cases {
		got := trunc(c.in, c.w)
		if !utf8.ValidString(got) {
			t.Errorf("trunc(%q, %d) = %q is not valid UTF-8", c.in, c.w, got)
		}
		if got != c.want {
			t.Errorf("trunc(%q, %d) = %q, want %q", c.in, c.w, got, c.want)
		}
		if n := utf8.RuneCountInString(got); c.w > 0 && n > c.w {
			t.Errorf("trunc(%q, %d) is %d characters wide", c.in, c.w, n)
		}
	}
}

func TestBar(t *testing.T) {
	cases := []struct {
		value, max float64
		width      int
		want       string
	}{
		{0, 100, 4, "    "},
		{50, 0, 4, "    "},
		{-1, 100, 4, "    "},
		{100, 100, 4, "████"},
		{250, 100, 4, "████"}, // clamped to full
		{50, 100, 4, "██  "},
		{20, 100, 2, "▌ "},   // partial cells round up to the next eighth
		{1, 1000, 4, "▏   "}, // anything non-zero is visible
		{10, 100, 0, ""},
		{10, 100, -2, ""},
	}
	for _, c := range cases {
		got := bar(c.value, c.max, c.width)
		if got != c.want {
			t.Errorf("bar(%v, %v, %d) = %q, want %q", c.value, c.max, c.width, got, c.want)
		}
		if n := utf8.RuneCountInString(got); c.width > 0 && n != c.width {
			t.Errorf("bar(%v, %v, %d) is %d cells wide", c.value, c.max, c.width, n)
		}
	}

	// The bar is always exactly as wide as asked, for any fraction.
	for i := 0; i <= 1000; i++ {
		if got := bar(float64(i), 1000, 13); utf8.RuneCountInString(got) != 13 {
			t.Fatalf("bar(%d, 1000, 13) = %q is not 13 cells", i, got)
		}
	}
	if !strings.HasPrefix(bar(999, 1000, 10), "█████████") {
		t.Errorf("bar(999, 1000, 10) = %q", bar(999, 1000, 10))
	}
}
