package sessionlog

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Quota failure classes. They label a failure by how a provider limit should be
// handled downstream, without ever carrying the raw provider text.
const (
	// QuotaNone is not a quota failure (or an unrecognized signal): the generic
	// failure path applies, never a hold.
	QuotaNone = ""
	// QuotaRateLimited is transient throttling: a short retry window, honor
	// Retry-After when present.
	QuotaRateLimited = "rate_limited"
	// QuotaExhausted is a spent subscription window (a plan's rolling limit):
	// retry at the window reset, otherwise a conservative default backoff.
	QuotaExhausted = "quota_exhausted"
	// QuotaBillingBlocked is a hard billing or account limit that waiting never
	// fixes: never auto-retried.
	QuotaBillingBlocked = "billing_blocked"
)

// Limit statuses a log line or a limit reading states. They match allocation.Status* so the
// engine stores them unchanged.
const (
	LimitAllowed  = "allowed"
	LimitWarning  = "warning"
	LimitRejected = "rejected"
)

// Reset sources on a QuotaEvent.
const (
	// ResetSourceProvider means the reset time or retry-after was parsed from
	// the provider's own structured event or error message.
	ResetSourceProvider = "provider"
	// ResetSourceDefault means the provider gave no time and the engine falls
	// back to its default wait.
	ResetSourceDefault = "default"
)

// Quota event sources for a failure classified from an agent's own error text. Each
// LimitTextKind carries one (limitTextReaders).
const (
	QuotaSourceClaudeErrorText   = "claude_error_text"
	QuotaSourceCodexErrorMessage = "codex_error_message"
	QuotaSourceGeminiQuotaError  = "gemini_quota_error"
	QuotaSourceOpenCodeError     = "opencode_error"
)

// QuotaEvent is the bounded, content-free description of a provider limit
// failure. It carries no provider text. The raw text still goes only to the
// owner-only diagnostic file.
type QuotaEvent struct {
	// Class is rate_limited, quota_exhausted or billing_blocked, or QuotaNone.
	Class string
	// ResetsAt is the window reset as Unix seconds, or 0 when unknown.
	ResetsAt int64
	// RetryAfterS is the provider's retry-after in seconds for a rate limit, or 0.
	RetryAfterS int64
	// ResetSource is ResetSourceProvider when ResetsAt or RetryAfterS was
	// parsed, else ResetSourceDefault.
	ResetSource string
	// Scope is empty for the whole account, or a model family ("opus",
	// "sonnet") when the provider names one.
	Scope string
	// Source names the signal that classified the failure.
	Source string
	// Overloaded marks provider capacity trouble (overloaded, 529). It keeps
	// the short rate-limit hold but is never the account's fault, so it is
	// never switchable.
	Overloaded bool
}

// Switchable reports whether a later automatic account switch may act on this
// event. Overloaded and 529 are provider capacity, not the account, so they
// never switch. An unclassified failure never switches either.
func (e QuotaEvent) Switchable() bool {
	if e.Overloaded {
		return false
	}
	switch e.Class {
	case QuotaExhausted, QuotaBillingBlocked, QuotaRateLimited:
		return true
	}
	return false
}

// Normalized fills ResetSource from the parsed fields and zeroes a non-quota
// event.
func (e QuotaEvent) Normalized() QuotaEvent {
	if e.Class == QuotaNone {
		return QuotaEvent{}
	}
	if e.ResetSource == "" {
		if e.ResetsAt > 0 || e.RetryAfterS > 0 {
			e.ResetSource = ResetSourceProvider
		} else {
			e.ResetSource = ResetSourceDefault
		}
	}
	return e
}

// LimitTextKind names the way an agent's own error text is read for a rate limit or a usage
// limit. Each kind maps to one classifier and to the source label a classified event carries
// (limitTextReaders). A row holds the kind and the phrases, never the classifier.
//
// The kind fixes which phrase lists of LimitText are read, in what order and what a provider
// overload means. A list a kind does not read stays empty.
type LimitTextKind string

const (
	// LimitTextNone means the agent's error text is never read as a limit. Every custom
	// adapter reads this way.
	LimitTextNone LimitTextKind = ""
	// LimitTextPlanWindow reads, in order: a billing stop (BillingBlocked or an HTTP 402), a
	// spent usage window that may name a model family (ExhaustedPattern, then Exhausted), a
	// provider overload as a short hold, then a rate limit (RateLimited or an HTTP 429).
	LimitTextPlanWindow LimitTextKind = "plan_window"
	// LimitTextCreditsWindow reads, in order: a billing stop (BillingBlocked), a spent usage
	// window (Exhausted), a provider overload as no limit at all, then a rate limit
	// (RateLimited or an HTTP 429).
	LimitTextCreditsWindow LimitTextKind = "credits_window"
	// LimitTextErrorClass reads the quota error class names the agent prints, in order: a
	// spent quota (Exhausted), a provider overload as no limit at all, then a retryable quota
	// error (RateLimited). An HTTP status number is not read.
	LimitTextErrorClass LimitTextKind = "error_class"
	// LimitTextRateLimitOnly reads a rate limit and nothing else: NotLimit and a provider
	// overload are no limit at all, then RateLimited, an HTTP 429 or RateLimitedPattern is a
	// rate limit.
	LimitTextRateLimitOnly LimitTextKind = "rate_limit_only"
)

// Valid reports whether k is a known limit text kind (LimitTextNone included).
func (k LimitTextKind) Valid() bool {
	switch k {
	case LimitTextNone, LimitTextPlanWindow, LimitTextCreditsWindow, LimitTextErrorClass, LimitTextRateLimitOnly:
		return true
	}
	return false
}

// LimitText is how one agent words a limit failure in its own error text, as plain data.
// The zero value reads no text as a limit.
//
// Every phrase is lower case and matches anywhere in the lower-cased text. Every pattern is a
// regular expression matched against the lower-cased text.
type LimitText struct {
	Kind LimitTextKind
	// BillingBlocked are phrases for a billing or account stop that waiting does not fix.
	BillingBlocked []string
	// Exhausted are phrases for a spent usage window or quota.
	Exhausted []string
	// ExhaustedPattern matches a spent usage window. Its first group holds the words between
	// "your" and "limit", which may name a model family.
	ExhaustedPattern string
	// ExhaustedCodes are the error codes the agent's own session log sets on a spent usage
	// window. A flagged log line with one of these codes and a rejected limit status is a usage
	// limit, and its reset time is read from the line instead of the text.
	ExhaustedCodes []string
	// RateLimited are phrases for a short rate limit.
	RateLimited []string
	// RateLimitedPattern matches a short rate limit that no phrase covers.
	RateLimitedPattern string
	// NotLimit are phrases for a failure that looks like a limit but is never held and retried.
	NotLimit []string
}

// LimitRow is one agent's LimitText with its patterns compiled. Build it once with
// NewLimitRow and pass it to every call. The zero value classifies nothing.
type LimitRow struct {
	LimitText
	// ExhaustedRe and RateLimitedRe are the compiled ExhaustedPattern and RateLimitedPattern.
	// Each is nil when the row has no such pattern.
	ExhaustedRe, RateLimitedRe *regexp.Regexp
}

// NewLimitRow compiles the patterns of t. It panics on a pattern that does not compile,
// because rows are fixed data checked by tests.
func NewLimitRow(t LimitText) LimitRow {
	return LimitRow{
		LimitText:     t,
		ExhaustedRe:   compileLimitPattern(t.ExhaustedPattern),
		RateLimitedRe: compileLimitPattern(t.RateLimitedPattern),
	}
}

// compileLimitPattern compiles a row pattern. An empty pattern is nil, which never matches.
func compileLimitPattern(p string) *regexp.Regexp {
	if p == "" {
		return nil
	}
	return regexp.MustCompile(p)
}

// Source returns the label an event classified by this row's kind carries, or "" for a
// kind with no classifier.
func (r LimitRow) Source() string { return limitTextReaders[r.Kind].source }

var (
	// Status numbers match only in an HTTP status context, so a stack frame
	// such as cli.js:402:17 never matches.
	word429Re = StatusPattern(429)
	word529Re = StatusPattern(529)
	word402Re = StatusPattern(402)
)

// StatusPattern matches an HTTP status number only in a status context: "(429)",
// "status 429", "http 429", "error: 429", "code 429" or the number followed by
// its reason phrase. The text is lowercased before matching.
func StatusPattern(n int) *regexp.Regexp {
	s := strconv.Itoa(n)
	return regexp.MustCompile(`\(` + s + `\)|(?:status(?: code)?|http|error|code)[:= ]+` + s + `\b|\b` + s +
		` (?:too many|rate|overloaded|payment|error|\w+_error)`)
}

// hasWord reports whether a precompiled word pattern matches s.
func hasWord(s string, re *regexp.Regexp) bool { return re.MatchString(s) }

// containsAny reports whether s contains any of the substrings.
func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// ClassifyLimitText classifies one piece of terminal error or stderr text with an agent's
// row. The caller must pass only the CLI's own error text (the final error object or
// stderr), never model output. An unrecognized text returns a zero event. now resolves a
// clock-only reset time.
func ClassifyLimitText(row LimitRow, text string, now time.Time) QuotaEvent {
	if strings.TrimSpace(text) == "" {
		return QuotaEvent{}
	}
	s := strings.ToLower(text)
	reader, ok := limitTextReaders[row.Kind]
	if !ok {
		return QuotaEvent{}
	}
	ev := reader.classify(s, row)
	ev.Source = reader.source
	if ev.Class == QuotaNone {
		return QuotaEvent{}
	}
	switch ev.Class {
	case QuotaExhausted:
		ev.ResetsAt = ParseResetTime(text, now)
	case QuotaRateLimited:
		ev.RetryAfterS = ParseRetryAfter(s)
	}
	return ev.Normalized()
}

// limitTextReader is the classifier for one kind and the source label its events carry.
type limitTextReader struct {
	classify func(s string, row LimitRow) QuotaEvent
	source   string
}

// limitTextReaders maps each kind to its classifier. This is the one place a kind becomes a
// classifier. A kind without a row classifies nothing.
var limitTextReaders = map[LimitTextKind]limitTextReader{
	LimitTextPlanWindow:    {classifyPlanWindowText, QuotaSourceClaudeErrorText},
	LimitTextCreditsWindow: {classifyCreditsWindowText, QuotaSourceCodexErrorMessage},
	LimitTextErrorClass:    {classifyErrorClassText, QuotaSourceGeminiQuotaError},
	LimitTextRateLimitOnly: {classifyRateLimitOnlyText, QuotaSourceOpenCodeError},
}

// LimitTextSources returns each kind that has a classifier with the source label its
// events carry. The map is a copy.
func LimitTextSources() map[LimitTextKind]string {
	out := make(map[LimitTextKind]string, len(limitTextReaders))
	for k, r := range limitTextReaders {
		out[k] = r.source
	}
	return out
}

func classifyPlanWindowText(s string, row LimitRow) QuotaEvent {
	// Billing and account hard stops first: waiting does not fix them. A bare
	// "billing period" mention is not one (a rolling window resets on its own).
	if containsAny(s, row.BillingBlocked...) || hasWord(s, word402Re) {
		return QuotaEvent{Class: QuotaBillingBlocked}
	}
	if row.ExhaustedRe != nil {
		if m := row.ExhaustedRe.FindStringSubmatch(s); m != nil {
			return QuotaEvent{Class: QuotaExhausted, Scope: ModelFamilyScope(m[1])}
		}
	}
	if containsAny(s, row.Exhausted...) {
		return QuotaEvent{Class: QuotaExhausted, Scope: ModelFamilyScope(s)}
	}
	if strings.Contains(s, "overloaded") || hasWord(s, word529Re) {
		return QuotaEvent{Class: QuotaRateLimited, Overloaded: true}
	}
	if containsAny(s, row.RateLimited...) || hasWord(s, word429Re) {
		return QuotaEvent{Class: QuotaRateLimited}
	}
	return QuotaEvent{}
}

// ModelFamilyScope names the model family a plan window limit message is scoped to.
func ModelFamilyScope(s string) string {
	switch {
	case strings.Contains(s, "opus"):
		return "opus"
	case strings.Contains(s, "sonnet"):
		return "sonnet"
	}
	return ""
}

func classifyCreditsWindowText(s string, row LimitRow) QuotaEvent {
	if containsAny(s, row.BillingBlocked...) {
		return QuotaEvent{Class: QuotaBillingBlocked}
	}
	if containsAny(s, row.Exhausted...) {
		return QuotaEvent{Class: QuotaExhausted}
	}
	// Server overload is provider capacity: not a quota event, and no hold,
	// exactly as before this mapping existed.
	if strings.Contains(s, "overloaded") || hasWord(s, word529Re) {
		return QuotaEvent{}
	}
	if containsAny(s, row.RateLimited...) || hasWord(s, word429Re) {
		return QuotaEvent{Class: QuotaRateLimited}
	}
	return QuotaEvent{}
}

// classifyRateLimitOnlyText classifies the text of an error event that only verifies a rate
// limit (OpenCode: its name and message). opencode 1.19.3 surfaced a provider 429 as
// "APIError: Too Many Requests: {\"status\":429,...}". A billing style quota failure, an
// overload, an auth failure or any other status stays unclassified, so none of them is held
// and retried. The row's RateLimitedPattern matches a JSON or key-value status field carrying
// 429, as in the error body {"status":429,"title":"Too Many Requests"}.
func classifyRateLimitOnlyText(s string, row LimitRow) QuotaEvent {
	if containsAny(s, row.NotLimit...) || hasWord(s, word529Re) {
		return QuotaEvent{}
	}
	if containsAny(s, row.RateLimited...) || hasWord(s, word429Re) || (row.RateLimitedRe != nil && row.RateLimitedRe.MatchString(s)) {
		return QuotaEvent{Class: QuotaRateLimited}
	}
	return QuotaEvent{}
}

func classifyErrorClassText(s string, row LimitRow) QuotaEvent {
	if containsAny(s, row.Exhausted...) {
		return QuotaEvent{Class: QuotaExhausted}
	}
	if strings.Contains(s, "overloaded") || hasWord(s, word529Re) {
		return QuotaEvent{}
	}
	// "suggested retry after" is appended by the CLI only to a retryable quota error.
	if containsAny(s, row.RateLimited...) {
		return QuotaEvent{Class: QuotaRateLimited}
	}
	return QuotaEvent{}
}
