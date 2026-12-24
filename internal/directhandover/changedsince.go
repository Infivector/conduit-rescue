package directhandover

import (
	"sort"
	"strings"

	"github.com/Infivector/conduit-rescue/internal/gitread"
)

// statEntry is one file line of a `git diff --stat`: the path, a key that changes when
// the file's change changes, and the line as the reader sees it.
type statEntry struct {
	path string
	key  string
	line string
}

// parseStat reads the file lines of a `git diff --stat`. The summary line and the note
// that the stat was cut have no bar and are skipped.
func parseStat(stat string) []statEntry {
	var out []statEntry
	for _, raw := range strings.Split(stat, "\n") {
		path, rest, ok := strings.Cut(raw, "|")
		path, rest = strings.TrimSpace(path), strings.TrimSpace(rest)
		if !ok || path == "" || rest == "" {
			continue
		}
		key := rest
		// The bar is scaled to the widest file, so it can change while a file does not.
		// The count in front of it does not.
		if f := strings.Fields(rest); len(f) > 0 && f[0] != "Bin" {
			key = f[0]
		}
		out = append(out, statEntry{path: path, key: key, line: path + " | " + rest})
	}
	return out
}

// ChangedSince compares the `git diff --stat` taken when an agent last ran with the one
// taken now and returns the files that differ, as stat lines: files whose change grew,
// shrank or is new first, then files whose change is gone. Both stats are against the
// task's starting point, so a file with the same count in both did not change since. It
// returns nothing when the stats match.
func ChangedSince(before, after string) []string {
	was := map[string]string{}
	for _, e := range parseStat(before) {
		was[e.path] = e.key
	}
	var out []string
	now := map[string]bool{}
	for _, e := range parseStat(after) {
		now[e.path] = true
		if k, ok := was[e.path]; !ok || k != e.key {
			out = append(out, e.line)
		}
	}
	for _, e := range parseStat(before) {
		if !now[e.path] {
			out = append(out, e.path+" | changes removed")
		}
	}
	return out
}

// ChangedSinceMarks compares the content marks taken when an agent last ran with the ones
// taken now, each a map from a repo-relative path to a hash of that file. It returns one
// line a file: files whose content differs or that are new first, then files that are gone.
// The lines are sorted by path. A file with the same mark in both did not change, whatever
// its line count says.
func ChangedSinceMarks(before, after map[string]string) []string {
	var changed, gone []string
	for p, h := range after {
		old, ok := before[p]
		switch {
		case !ok:
			changed = append(changed, gitread.DisplayPath(p)+" | new file")
		case old != h:
			changed = append(changed, gitread.DisplayPath(p)+" | content changed")
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			gone = append(gone, gitread.DisplayPath(p)+" | changes removed")
		}
	}
	sort.Strings(changed)
	sort.Strings(gone)
	return append(changed, gone...)
}

// ChangedSinceWithMarks is ChangedSince plus the content marks: every line the stat
// comparison gives, then each file the marks name that the stat comparison did not. The
// stat misses an edit that keeps the line count, a new untracked file and a file past the
// end of the cut stat; the marks see all three.
func ChangedSinceWithMarks(beforeStat, afterStat string, beforeMarks, afterMarks map[string]string) []string {
	out := ChangedSince(beforeStat, afterStat)
	seen := map[string]bool{}
	for _, l := range out {
		p, _, _ := strings.Cut(l, " | ")
		seen[p] = true
	}
	for _, l := range ChangedSinceMarks(beforeMarks, afterMarks) {
		p, _, _ := strings.Cut(l, " | ")
		if !seen[p] {
			out = append(out, l)
		}
	}
	return out
}
