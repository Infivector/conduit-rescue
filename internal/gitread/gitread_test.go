package gitread_test

import (
	"os"
	"reflect"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/gitread"
)

// The lists below are hand copies of the guard as it is written. A change to the guard must
// change the copy too, so no setting can drop out unseen.

var literalConfigArgs = []string{
	"-c", "core.hooksPath=" + os.DevNull,
	"-c", "core.fsmonitor=",
}

var literalEnvAllowed = []string{
	"PATH",
	"HOME",
	"TMPDIR", "TEMP", "TMP",
	"SYSTEMROOT", "windir", "ComSpec", "PATHEXT", "USERPROFILE",
	"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL",
	"GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL",
}

var literalEnvPinned = []string{
	"GIT_TERMINAL_PROMPT=0",
	"GIT_ASKPASS=",
	"GIT_EDITOR=true",
	"GIT_PAGER=cat",
	"GIT_NO_LAZY_FETCH=1",
}

func TestConfigArgsEqualTheLiteralCopy(t *testing.T) {
	got := gitread.ConfigArgs()
	if !reflect.DeepEqual(got, literalConfigArgs) {
		t.Fatalf("ConfigArgs() = %#v, want %#v", got, literalConfigArgs)
	}
	got[1] = "changed"
	if again := gitread.ConfigArgs(); !reflect.DeepEqual(again, literalConfigArgs) {
		t.Errorf("ConfigArgs() shares its backing array: after a caller edit it returns %#v", again)
	}
}

func TestEnvEqualsTheLiteralCopy(t *testing.T) {
	knowsAll := func(k string) (string, bool) { return "value-of-" + k, true }
	want := make([]string, 0, len(literalEnvAllowed)+len(literalEnvPinned))
	for _, k := range literalEnvAllowed {
		want = append(want, k+"=value-of-"+k)
	}
	want = append(want, literalEnvPinned...)
	if got := gitread.Env(knowsAll); !reflect.DeepEqual(got, want) {
		t.Errorf("Env(knows every name) = %#v\nwant %#v", got, want)
	}

	knowsNone := func(string) (string, bool) { return "", false }
	if got := gitread.Env(knowsNone); !reflect.DeepEqual(got, literalEnvPinned) {
		t.Errorf("Env(knows no name) = %#v, want only the pinned settings %#v", got, literalEnvPinned)
	}
}

func TestReadFlagsEqualTheLiteralCopy(t *testing.T) {
	for _, c := range []struct{ name, got, want string }{
		{"NoOptionalLocks", gitread.NoOptionalLocks, "--no-optional-locks"},
		{"NoExtDiff", gitread.NoExtDiff, "--no-ext-diff"},
		{"NoTextconv", gitread.NoTextconv, "--no-textconv"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
}

// TestDisplayPathQuotesADirectionControl: a path that holds a direction control is quoted, so
// a name cannot show its letters in another order than its bytes. Other letters stay as they
// are.
func TestDisplayPathQuotesADirectionControl(t *testing.T) {
	for _, r := range []rune{0x061c, 0x200e, 0x200f, 0x202a, 0x202b, 0x202c, 0x202d, 0x202e, 0x2066, 0x2067, 0x2068, 0x2069} {
		if !gitread.DirectionControl(r) {
			t.Errorf("%U is not a direction control", r)
		}
		p := "src/a" + string(r) + "b.go"
		if got := gitread.DisplayPath(p); got == p {
			t.Errorf("DisplayPath(%q) is not quoted", p)
		}
	}
	for _, p := range []string{"src/main.go", "src/café.go", "src/日本語.go", "src/عربي.go"} {
		if got := gitread.DisplayPath(p); got != p {
			t.Errorf("DisplayPath(%q) = %q", p, got)
		}
	}
}
