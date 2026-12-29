package ci

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestCommittedCIWorkflow(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(moduleRoot(t), ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var ci struct {
		On          map[string]map[string][]string `yaml:"on"`
		Permissions map[string]string              `yaml:"permissions"`
		Jobs        map[string]struct {
			RunsOn   string `yaml:"runs-on"`
			Timeout  int    `yaml:"timeout-minutes"`
			Strategy struct {
				FailFast *bool               `yaml:"fail-fast"`
				Matrix   map[string][]string `yaml:"matrix"`
			} `yaml:"strategy"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(body, &ci); err != nil {
		t.Fatal(err)
	}

	// Adding a tags filter to push would also run CI on release tags.
	want := map[string]map[string][]string{
		"push":              {"branches": {"**"}},
		"pull_request":      {"branches": {"main"}},
		"workflow_dispatch": nil,
	}
	if !reflect.DeepEqual(ci.On, want) {
		t.Errorf("CI triggers = %#v, want %#v", ci.On, want)
	}
	if !maps.Equal(ci.Permissions, map[string]string{"contents": "read"}) {
		t.Errorf("CI permissions = %v, want read-only contents", ci.Permissions)
	}
	for name, job := range ci.Jobs {
		if job.Timeout <= 0 {
			t.Errorf("job %s has no timeout", name)
		}
	}

	desktop := ci.Jobs["desktop"]
	if desktop.RunsOn != "${{ matrix.os }}" {
		t.Errorf("desktop runs-on = %q, want the OS matrix", desktop.RunsOn)
	}
	if fast := desktop.Strategy.FailFast; fast == nil || *fast {
		t.Error("desktop must explicitly disable fail-fast so every OS reports its result")
	}
	runners := desktop.Strategy.Matrix["os"]
	slices.Sort(runners)
	if !slices.Equal(runners, []string{"macos-latest", "ubuntu-24.04", "windows-latest"}) {
		t.Errorf("desktop OS matrix = %v, want native macOS, Linux and Windows runners", runners)
	}
}
