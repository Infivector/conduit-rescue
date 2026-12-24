package rescueexec

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// banned are the network packages the runner may not reach. It may run programs, which is its
// job, and nothing else is added to what the gated packages may reach.
var banned = map[string]bool{"net": true, "net/http": true, "crypto/tls": true}

func TestRunnerReachesNoNetworkPackage(t *testing.T) {
	dir, _ := os.Getwd()
	root := filepath.Dir(filepath.Dir(dir))
	for _, goos := range []string{"darwin", "linux", "windows"} {
		cmd := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", "./internal/rescueexec")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOOS="+goos)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("GOOS=%s go list: %v\n%s", goos, err, out)
		}
		for _, p := range strings.Fields(string(out)) {
			if banned[p] {
				t.Errorf("GOOS=%s: the runner reaches %s", goos, p)
			}
			if strings.HasPrefix(p, "github.com/") && !strings.HasPrefix(p, "github.com/Infivector/conduit-rescue/internal/rescueexec") {
				t.Errorf("GOOS=%s: the runner reaches module package %s", goos, p)
			}
		}
	}
}
