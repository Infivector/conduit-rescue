package sessionlog

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// clockJustPassed is how long after a clock-only reset the text is still read
// as "just ended" rather than "tomorrow".
const clockJustPassed = 5 * time.Minute

// MaxQuotaWindow bounds a plausible reset: a reset further away than this is
// treated as unparsed rather than trusted.
const MaxQuotaWindow = 8 * 24 * time.Hour

// MaxRetryAfter bounds a plausible retry-after.
const MaxRetryAfter = 24 * time.Hour

var (
	retryAfterRe = regexp.MustCompile(`retry[- ]after[":=\s]+(\d+(?:\.\d+)?)\s*(ms|milliseconds|s|sec|seconds|m|min|minutes)?`)
	retryInRe    = regexp.MustCompile(`(?:retry|try again) in (\d+(?:\.\d+)?)\s*(ms|milliseconds|s|sec|seconds|m|min|minutes)`)
	retryDelayRe = regexp.MustCompile(`"?retrydelayms"?\s*[:=]\s*(\d+)`)

	// resetAnchorRe finds the text after a reset marker.
	resetAnchorRe = regexp.MustCompile(`(?:resets?(?: at| on)?|try again at|available again at|will reset at)\s+(.+)`)
	relativeInRe  = regexp.MustCompile(`(?:try again|resets?|retry) (?:in|after) ((?:\d+\s*(?:days?|d|hours?|hrs?|h|minutes?|mins?|m|seconds?|secs?|s)[\s,and]*)+)`)
	relUnitRe     = regexp.MustCompile(`(\d+)\s*(days?|d|hours?|hrs?|h|minutes?|mins?|m|seconds?|secs?|s)`)
	clockRe       = regexp.MustCompile(`(?:(?P<wd>mon|tue|wed|thu|fri|sat|sun)[a-z]*\.?,?\s+)?(?:(?P<mo>jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?\s+(?P<day>\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(?P<year>\d{4}))?(?:,?\s+(?:at\s+)?)?)?(?P<h>\d{1,2})(?::(?P<min>\d{2}))?\s*(?P<ap>am|pm)(?:\s*\((?P<tz>[a-z_]+(?:/[a-z_+\-0-9]+)*)\))?`)
	rfc3339Re     = regexp.MustCompile(`\d{4}-\d{2}-\d{2}t\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:z|[+-]\d{2}:\d{2})`)
	weekdays      = map[string]time.Weekday{"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday,
		"wed": time.Wednesday, "thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday}
	months = map[string]time.Month{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
		"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
)

// ParseRetryAfter reads a retry-after or retry delay from error text, in
// seconds (rounded up), or 0 when absent or implausible. text must be
// lowercased.
func ParseRetryAfter(text string) int64 {
	var secs float64
	switch {
	case retryDelayRe.MatchString(text):
		m := retryDelayRe.FindStringSubmatch(text)
		ms, _ := strconv.ParseFloat(m[1], 64)
		secs = ms / 1000
	case retryAfterRe.MatchString(text):
		m := retryAfterRe.FindStringSubmatch(text)
		secs = unitSeconds(m[1], m[2])
	case retryInRe.MatchString(text):
		m := retryInRe.FindStringSubmatch(text)
		secs = unitSeconds(m[1], m[2])
	default:
		return 0
	}
	if secs <= 0 || secs > MaxRetryAfter.Seconds() {
		return 0
	}
	return int64(math.Ceil(secs))
}

func unitSeconds(num, unit string) float64 {
	v, _ := strconv.ParseFloat(num, 64)
	switch unit {
	case "ms", "milliseconds":
		return v / 1000
	case "m", "min", "minutes":
		return v * 60
	}
	return v
}

// ParseResetTime reads a reset time from error text such as "resets 3:45pm",
// "resets Oct 12, 3pm (America/New_York)" or "Try again at Oct 12th, 2026
// 3:45 PM." It returns Unix seconds, or 0 when absent or implausible. A
// clock-only time resolves to its next occurrence. text is matched
// case-insensitively.
func ParseResetTime(text string, now time.Time) int64 {
	t := strings.ToLower(text)
	if m := relativeInRe.FindStringSubmatch(t); m != nil {
		var total int64
		for _, u := range relUnitRe.FindAllStringSubmatch(m[1], -1) {
			n, _ := strconv.ParseInt(u[1], 10, 64)
			switch u[2][0] {
			case 'd':
				total += n * 86400
			case 'h':
				total += n * 3600
			case 'm':
				total += n * 60
			default:
				total += n
			}
		}
		return BoundedReset(now.Add(time.Duration(total)*time.Second), now)
	}
	a := resetAnchorRe.FindStringSubmatch(t)
	if a == nil {
		return 0
	}
	rest := a[1]
	if s := rfc3339Re.FindString(rest); s != "" {
		if ts, err := time.Parse(time.RFC3339, strings.ToUpper(s)); err == nil {
			return BoundedReset(ts, now)
		}
	}
	m := clockRe.FindStringSubmatch(rest)
	if m == nil {
		return 0
	}
	g := func(name string) string { return m[clockRe.SubexpIndex(name)] }
	loc := now.Location()
	if g("tz") != "" {
		if l, err := time.LoadLocation(ZoneName(text, g("tz"))); err == nil {
			loc = l
		}
	}
	hour, _ := strconv.Atoi(g("h"))
	min := 0
	if g("min") != "" {
		min, _ = strconv.Atoi(g("min"))
	}
	if hour < 1 || hour > 12 || min > 59 {
		return 0
	}
	if g("ap") == "pm" && hour != 12 {
		hour += 12
	}
	if g("ap") == "am" && hour == 12 {
		hour = 0
	}
	local := now.In(loc)
	var cand time.Time
	switch {
	case g("mo") != "":
		day, _ := strconv.Atoi(g("day"))
		year := local.Year()
		if g("year") != "" {
			year, _ = strconv.Atoi(g("year"))
		}
		cand = time.Date(year, months[g("mo")], day, hour, min, 0, 0, loc)
		if g("year") == "" && !cand.After(now) {
			cand = cand.AddDate(1, 0, 0)
		}
	case g("wd") != "":
		// A weekday names the next such day, today included while its time is
		// still ahead.
		target := weekdays[g("wd")]
		days := (int(target) - int(local.Weekday()) + 7) % 7
		cand = time.Date(local.Year(), local.Month(), local.Day()+days, hour, min, 0, 0, loc)
		if !cand.After(now) {
			cand = cand.AddDate(0, 0, 7)
		}
	default:
		cand = time.Date(local.Year(), local.Month(), local.Day(), hour, min, 0, 0, loc)
		if !cand.After(now) {
			// A clock time that only just passed means the window ended while the
			// CLI's own retries ran or the engine read the text, not tomorrow.
			// Use the default wait. A time well past is the next day's.
			if now.Sub(cand) <= clockJustPassed {
				return 0
			}
			cand = cand.AddDate(0, 0, 1)
		}
	}
	return BoundedReset(cand, now)
}

// ZoneName recovers the original-case zone name, since IANA names are
// case-sensitive and the match ran on lowercased text. The search and the slice
// both use original: lowercasing can change byte lengths (an invalid byte
// becomes three), so an offset found in the lowered copy does not point at the
// same place in the original.
func ZoneName(original, lower string) string {
	re, err := regexp.Compile(`(?i)\(` + regexp.QuoteMeta(lower) + `\)`)
	if err != nil {
		return lower
	}
	if loc := re.FindStringIndex(original); loc != nil {
		return original[loc[0]+1 : loc[1]-1]
	}
	return lower
}

// BoundedReset returns t as Unix seconds when it is after now and at most
// MaxQuotaWindow away, else 0.
func BoundedReset(t, now time.Time) int64 {
	if !t.After(now) || t.Sub(now) > MaxQuotaWindow {
		return 0
	}
	return t.Unix()
}

// NormalizeEpoch reduces an epoch that may be in milliseconds or microseconds
// to seconds. The result is still bounded by the caller.
func NormalizeEpoch(v int64) int64 {
	for i := 0; i < 2 && v > 100_000_000_000; i++ {
		v /= 1000
	}
	return v
}
