package sessionlog

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// gatePackages are the packages a session log command links. Their whole import graph must
// hold no network, process, database or declaration package.
var gatePackages = []string{
	"./internal/sessionlog",
	"./internal/gitread",
	"./internal/directhandover",
	"./internal/rescue",
}

// gateBanned are the standard packages none of them may reach.
var gateBanned = map[string]bool{
	"net":          true,
	"net/http":     true,
	"crypto/tls":   true,
	"os/exec":      true,
	"database/sql": true,
}

// gateAllowed are the only module packages they may reach. Every other module package fails,
// agentdecl among them, and so does any package from outside the standard library and the
// module.
var gateAllowed = map[string]bool{
	"github.com/Infivector/conduit-rescue/internal/agentid":        true,
	"github.com/Infivector/conduit-rescue/internal/secretscan":     true,
	"github.com/Infivector/conduit-rescue/internal/fsatomic":       true,
	"github.com/Infivector/conduit-rescue/internal/platformfs":     true,
	"github.com/Infivector/conduit-rescue/internal/sessionlog":     true,
	"github.com/Infivector/conduit-rescue/internal/gitread":        true,
	"github.com/Infivector/conduit-rescue/internal/directhandover": true,
	"github.com/Infivector/conduit-rescue/internal/rescue":         true,
}

// gateModuleRoot walks up from the test's directory to the folder holding go.mod.
func gateModuleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// TestImportGate runs go list -deps on the gate packages for each platform the app ships on
// and fails on a banned or unlisted package. Test files are not part of the graph go list
// prints, so a test may still import what the code may not.
func TestImportGate(t *testing.T) {
	root := gateModuleRoot(t)
	for _, goos := range []string{"darwin", "linux", "windows"} {
		args := append([]string{"list", "-deps", "-f", "{{.ImportPath}} {{.Standard}}"}, gatePackages...)
		cmd := exec.Command("go", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOOS="+goos)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("GOOS=%s go list: %v\n%s", goos, err, out)
		}
		var bad []string
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			path, standard, _ := strings.Cut(line, " ")
			switch {
			case gateBanned[path]:
				bad = append(bad, path+" (banned)")
			case standard == "true":
			case !gateAllowed[path]:
				bad = append(bad, path+" (not in the allowlist)")
			}
		}
		sort.Strings(bad)
		if len(bad) > 0 {
			t.Errorf("GOOS=%s: the session log packages reach:\n  %s", goos, strings.Join(bad, "\n  "))
		}
	}
}
