package ssrftest

import (
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"testing"
)

var loadtestReference = regexp.MustCompile(`(?i)load[-_ ]?test`)

// The load test builds relax netguard, the rate limits and the egress proxy. No file that builds,
// configures or deploys production may mention them.
func TestProductionNeverUsesLoadtestBuild(t *testing.T) {
	repo := os.DirFS("../..")
	var dockerfiles int
	check := func(name, content string) {
		if match := loadtestReference.FindString(content); match != "" {
			t.Errorf("%s contains %q: load test builds must stay out of production", name, match)
		}
	}
	err := fs.WalkDir(repo, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch {
			case name == "loadtest", name == ".git", entry.Name() == "node_modules", entry.Name() == ".next":
				return fs.SkipDir
			}
			return nil
		}
		isDockerfile := strings.HasPrefix(path.Base(name), "Dockerfile")
		if isDockerfile {
			dockerfiles++
		}
		if isDockerfile || strings.HasPrefix(name, "deploy/") ||
			strings.HasPrefix(name, "services/egress-proxy/") || strings.HasPrefix(name, "services/chrome/") {
			content, err := fs.ReadFile(repo, name)
			if err != nil {
				return err
			}
			check(name, string(content))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if dockerfiles < 7 {
		t.Errorf("found %d Dockerfiles, want at least the seven production ones", dockerfiles)
	}

	workflow, err := fs.ReadFile(repo, ".github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	// Both jobs that publish and deploy come after this line.
	_, publish, found := strings.Cut(strings.ReplaceAll(string(workflow), "\r\n", "\n"), "\n  image:\n")
	publish, _, ended := strings.Cut(publish, "\n  ci-ok:\n")
	if !found || !ended {
		t.Fatal("cannot find the image and deploy jobs in ci.yml")
	}
	check("ci.yml image and deploy jobs", publish)
}
