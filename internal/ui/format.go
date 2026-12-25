package ui

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ANSI color helpers. All are no-ops when the renderer has color disabled;
// callers go through (*Renderer).c.
const (
	reset   = "\x1b[0m"
	bold    = "\x1b[1m"
	dim     = "\x1b[2m"
	red     = "\x1b[31m"
	green   = "\x1b[32m"
	yellow  = "\x1b[33m"
	blue    = "\x1b[34m"
	magenta = "\x1b[35m"
	cyan    = "\x1b[36m"
	gray    = "\x1b[90m"

	clearScreen = "\x1b[H\x1b[2J\x1b[3J"
	hideCursor  = "\x1b[?25l"
	showCursor  = "\x1b[?25h"
	cursorHome  = "\x1b[H"
	clearToEnd  = "\x1b[0J"
)

// commaUint formats an unsigned integer with thousands separators.
func commaUint(n uint64) string {
	s := strconv.FormatUint(n, 10)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
	}
	for i := pre; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// humanShort formats a count compactly for dense tables: 138, 980.0k, 6.5M,
// 3.1G. The result is at most 6 characters wide, so it always fits the
// 7-character cells of the IPI matrix with a separating space.
func humanShort(n uint64) string {
	if n < 1000 {
		return strconv.FormatUint(n, 10)
	}
	const units = "kMGTPE"
	f := float64(n) / 1e3
	u := 0
	// 999.95 is where one decimal would round up to "1000.0".
	for f >= 999.95 && u < len(units)-1 {
		f /= 1e3
		u++
	}
	return strconv.FormatFloat(f, 'f', 1, 64) + units[u:u+1]
}

// rate formats interrupts/sec compactly: 2.50G, 1.20M, 34.5k, 980, 12.5, 0.
// The thresholds sit where the smaller unit would round up to four digits,
// so the result is at most 7 characters wide. A value that is not a number
// (NaN, infinite) is shown as "-", like a rate that is not known yet.
func rate(r float64) string {
	switch {
	case math.IsNaN(r) || math.IsInf(r, 0):
		return "-"
	case r <= 0:
		return "0"
	case r >= 999950:
		const units = "MGTPE"
		f := r / 1e6
		u := 0
		// 999.995 is where two decimals would round up to "1000.00".
		for f >= 999.995 && u < len(units)-1 {
			f /= 1e3
			u++
		}
		return strconv.FormatFloat(f, 'f', 2, 64) + units[u:u+1]
	case r >= 999.5:
		return strconv.FormatFloat(r/1e3, 'f', 1, 64) + "k"
	case r >= 99.95:
		return strconv.FormatFloat(r, 'f', 0, 64)
	default:
		return strconv.FormatFloat(r, 'f', 1, 64)
	}
}

// padRight left-justifies s into width w (no truncation shorter than s).
// Widths are counted in characters, not bytes.
func padRight(s string, w int) string {
	n := utf8.RuneCountInString(s)
	if n >= w {
		return s
	}
	return s + strings.Repeat(" ", w-n)
}

// padLeft right-justifies s into width w.
func padLeft(s string, w int) string {
	n := utf8.RuneCountInString(s)
	if n >= w {
		return s
	}
	return strings.Repeat(" ", w-n) + s
}

// trunc clamps s to at most w characters, adding an ellipsis when cut.
func trunc(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= w {
		return s
	}
	runes := []rune(s)
	if w <= 1 {
		return string(runes[:w])
	}
	return string(runes[:w-1]) + "…"
}

// bar renders a proportional bar of the given cell width using block glyphs.
func bar(value, max float64, width int) string {
	if width <= 0 {
		return ""
	}
	if max <= 0 || value <= 0 {
		return strings.Repeat(" ", width)
	}
	frac := value / max
	if frac > 1 {
		frac = 1
	}
	full := int(frac * float64(width))
	rem := frac*float64(width) - float64(full)
	parts := []rune("▏▎▍▌▋▊▉█")
	var b strings.Builder
	for i := 0; i < full && i < width; i++ {
		b.WriteRune('█')
	}
	if full < width && rem > 0 {
		idx := int(rem * 8)
		if idx > 7 {
			idx = 7
		}
		b.WriteRune(parts[idx])
		full++
	}
	for i := full; i < width; i++ {
		b.WriteByte(' ')
	}
	return b.String()
}
