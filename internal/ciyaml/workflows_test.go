// Package ciyaml guards the GitHub Actions definitions in this repository.
//
// GitHub rejects a workflow that contains duplicate mapping keys, and the only
// symptom is a run that fails with zero jobs ("startup_failure") and no log to
// read. That happened once already: the release workflow ended up with two
// `env:` keys in the build job after the signing secrets were added, and every
// release run silently produced no jobs.
//
// This test parses each workflow with a strict YAML decoder so that class of
// mistake fails locally and in CI instead of on the next release.
package ciyaml

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func workflowDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", ".github", "workflows")
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("workflow directory %q: %v", dir, err)
	}
	return dir
}

func TestWorkflowsAreStrictYAML(t *testing.T) {
	dir := workflowDir(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %q: %v", dir, err)
	}

	checked := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml") {
			continue
		}
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: read: %v", name, err)
			continue
		}

		// Unmarshalling into a map walks every mapping, so a duplicate key in any
		// job, step or matrix entry is reported here.
		var document map[string]any
		if err := yaml.Unmarshal(data, &document); err != nil {
			t.Errorf("%s: invalid workflow YAML: %v", name, err)
			continue
		}
		for _, required := range []string{"on", "jobs"} {
			if _, ok := document[required]; !ok {
				t.Errorf("%s: missing top-level %q", name, required)
			}
		}
		checked++
	}

	if checked == 0 {
		t.Fatal("no workflow files were checked")
	}
}
