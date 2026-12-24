package sessionlog

import "bytes"

// A skim reads only the top level of a JSON line, to tell without a full decode that the line
// can give no entry. It may let a line through that gives nothing, and never skips one that
// gives something: on any doubt it lets the line through to the full decode.
//
// For a line that is valid JSON the skim is exact. For one that is not, the skim checks only
// the top level and the nesting of brackets and strings, so a broken value deep inside a line
// it skips is not counted as odd. Such a line gives no entry either way.

// skimTop walks a JSON object's top-level members and calls fn with each key, between its
// quotes, and each raw value. It returns false when it cannot read the line safely: the line
// is not an object, a key holds an escape or a byte outside ASCII, or the structure is broken.
// Go's decoder matches keys without regard to case and folds some letters outside ASCII, so a
// key outside plain ASCII is always a doubt.
func skimTop(line []byte, fn func(key, val []byte)) bool {
	i := skipSpace(line, 0)
	if i >= len(line) || line[i] != '{' {
		return false
	}
	i = skipSpace(line, i+1)
	if i < len(line) && line[i] == '}' {
		return skipSpace(line, i+1) == len(line)
	}
	for i < len(line) {
		if line[i] != '"' {
			return false
		}
		end := i + 1
		for end < len(line) && line[end] != '"' {
			if line[end] == '\\' || line[end] >= 0x80 {
				return false
			}
			end++
		}
		if end >= len(line) {
			return false
		}
		key := line[i+1 : end]
		i = skipSpace(line, end+1)
		if i >= len(line) || line[i] != ':' {
			return false
		}
		i = skipSpace(line, i+1)
		vend, ok := skipValue(line, i)
		if !ok {
			return false
		}
		fn(key, line[i:vend])
		i = skipSpace(line, vend)
		if i >= len(line) {
			return false
		}
		switch line[i] {
		case ',':
			i = skipSpace(line, i+1)
		case '}':
			return skipSpace(line, i+1) == len(line)
		default:
			return false
		}
	}
	return false
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

// skipValue returns the end of the value that starts at i.
func skipValue(b []byte, i int) (int, bool) {
	if i >= len(b) {
		return 0, false
	}
	switch b[i] {
	case '"':
		return skipString(b, i)
	case '{', '[':
		return skipNested(b, i)
	}
	j := i
	for j < len(b) && !bytes.ContainsRune([]byte(",}] \t\r\n"), rune(b[j])) {
		j++
	}
	return j, j > i
}

// skipString returns the end of the string whose opening quote is at i.
func skipString(b []byte, i int) (int, bool) {
	j := i + 1
	for {
		k := bytes.IndexByte(b[j:], '"')
		if k < 0 {
			return 0, false
		}
		q := j + k
		n := 0
		for p := q - 1; p > i && b[p] == '\\'; p-- {
			n++
		}
		if n%2 == 0 {
			return q + 1, true
		}
		j = q + 1
	}
}

// skipNested returns the end of the object or array that opens at i.
func skipNested(b []byte, i int) (int, bool) {
	depth := 0
	j := i
	for {
		k := bytes.IndexAny(b[j:], "\"{}[]")
		if k < 0 {
			return 0, false
		}
		j += k
		switch b[j] {
		case '"':
			end, ok := skipString(b, j)
			if !ok {
				return 0, false
			}
			j = end
			continue
		case '{', '[':
			depth++
		default:
			depth--
		}
		j++
		if depth == 0 {
			return j, true
		}
	}
}

// keyIs reports whether a plain ASCII key matches name without regard to case, as Go's decoder
// matches it.
func keyIs(key []byte, name string) bool { return bytes.EqualFold(key, []byte(name)) }

// plainString returns a string value with no escape, or false.
func plainString(v []byte) (string, bool) {
	if len(v) < 2 || v[0] != '"' || bytes.IndexByte(v, '\\') >= 0 {
		return "", false
	}
	return string(v[1 : len(v)-1]), true
}

// skimArray calls fn with each raw element of a JSON array. It returns false when it cannot
// read the array safely.
func skimArray(v []byte, fn func(elem []byte)) bool {
	i := skipSpace(v, 0)
	if i >= len(v) || v[i] != '[' {
		return false
	}
	i = skipSpace(v, i+1)
	if i < len(v) && v[i] == ']' {
		return skipSpace(v, i+1) == len(v)
	}
	for i < len(v) {
		end, ok := skipValue(v, i)
		if !ok {
			return false
		}
		fn(v[i:end])
		i = skipSpace(v, end)
		if i >= len(v) {
			return false
		}
		switch v[i] {
		case ',':
			i = skipSpace(v, i+1)
		case ']':
			return skipSpace(v, i+1) == len(v)
		default:
			return false
		}
	}
	return false
}

// claudeLineInert reports that a Claude Code line can give no entry, without decoding it. It
// mirrors claudeEntries:
//
//   - Only a line whose type is "user" or "assistant" gives an entry.
//   - A sidechain line gives none, and nor does a user line marked isMeta.
//   - A user line gives an entry only from string content or a block whose type is "text", so
//     one whose content is a list with no text block gives none. Tool results are such lists.
//
// The decoder keeps the last of repeated keys, so the skim does too. A repeated "message" is
// merged into one value, but its content is still the last one given, so the skim reads the
// content of the last message that has one: a last message with no content is a doubt. A type
// that is not a plain string is a doubt, and so is any content but a list of objects.
func claudeLineInert(line []byte) bool {
	var typ, meta, side, msg []byte
	if !skimTop(line, func(k, v []byte) {
		switch {
		case keyIs(k, "type"):
			typ = v
		case keyIs(k, "isMeta"):
			meta = v
		case keyIs(k, "isSidechain"):
			side = v
		case keyIs(k, "message"):
			msg = v
		}
	}) {
		return false
	}
	if string(side) == "true" {
		return true
	}
	if typ == nil {
		return true
	}
	t, ok := plainString(typ)
	switch {
	case !ok:
		return false
	case t == "user":
		return string(meta) == "true" || claudeUserHasNoText(msg)
	case t == "assistant":
		return false
	}
	return true
}

// claudeUserHasNoText reports that a user message's content is a list of objects none of
// whose type is "text". A message with no content is not a list, so it is a doubt: an earlier
// repeat of the message may hold the content.
func claudeUserHasNoText(msg []byte) bool {
	var content []byte
	if !skimTop(msg, func(k, v []byte) {
		if keyIs(k, "content") {
			content = v
		}
	}) {
		return false
	}
	none := true
	ok := skimArray(content, func(elem []byte) {
		var bt []byte
		if !skimTop(elem, func(k, v []byte) {
			if keyIs(k, "type") {
				bt = v
			}
		}) {
			none = false
			return
		}
		if t, plain := plainString(bt); !plain || t == "text" {
			none = false
		}
	})
	return ok && none
}
