package sessionlog

import "regexp"

// RefFormat names the shape of the session ids an agent's CLI issues. Each format maps to the
// pattern that checks it (refFormats). A row holds the format, never the pattern.
type RefFormat string

const (
	// RefFormatNone means no shape is known, so every session ref is refused. Every custom
	// adapter reads this way.
	RefFormatNone RefFormat = ""
	// RefFormatUUID is a UUID in the 8-4-4-4-12 hex form.
	RefFormatUUID RefFormat = "uuid"
	// RefFormatSesToken is "ses_" followed by letters and digits.
	RefFormatSesToken RefFormat = "ses_token"
	// RefFormatStampHex is a date, a time and six hex digits joined by underscores.
	RefFormatStampHex RefFormat = "stamp_hex"
)

// Valid reports whether f is a known session ref format (RefFormatNone included).
func (f RefFormat) Valid() bool {
	switch f {
	case RefFormatNone, RefFormatUUID, RefFormatSesToken, RefFormatStampHex:
		return true
	}
	return false
}

// refFormats maps each session ref format to the pattern that checks it. This is the one
// place a format becomes a pattern. A format without a row matches nothing.
var refFormats = map[RefFormat]*regexp.Regexp{
	RefFormatUUID:     uuidRefRE,
	RefFormatSesToken: openCodeRefRE,
	RefFormatStampHex: hermesRefRE,
}

var (
	uuidRefRE     = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	openCodeRefRE = regexp.MustCompile(`^ses_[A-Za-z0-9]+$`)
	hermesRefRE   = regexp.MustCompile(`^[0-9]{8}_[0-9]{6}_[0-9a-f]{6}$`)
)

// ValidRef reports whether ref has the shape format names. A format without a pattern
// matches nothing.
func ValidRef(format RefFormat, ref string) bool {
	shape := refFormats[format]
	return shape != nil && shape.MatchString(ref)
}

// RefFormatPatterns returns each format that has a pattern with that pattern. The map is a
// copy.
func RefFormatPatterns() map[RefFormat]*regexp.Regexp {
	out := make(map[RefFormat]*regexp.Regexp, len(refFormats))
	for f, re := range refFormats {
		out[f] = re
	}
	return out
}
