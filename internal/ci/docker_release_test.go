package ci

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDockerReleaseWorkflowPublishesMultiArchToGHCR(t *testing.T) {
	root := moduleRoot(t)
	path := filepath.Join(root, ".github", "workflows", "docker-release.yml")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var doc struct {
		On struct {
			Release struct {
				Types []string `yaml:"types"`
			} `yaml:"release"`
			Push any `yaml:"push"`
		} `yaml:"on"`
		Permissions map[string]string `yaml:"permissions"`
		Jobs        map[string]struct {
			RunsOn string         `yaml:"runs-on"`
			Steps  []workflowStep `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("parse docker-release.yml: %v", err)
	}
	if len(doc.On.Release.Types) != 1 || doc.On.Release.Types[0] != "published" {
		t.Fatalf("release trigger types = %v, want [published]", doc.On.Release.Types)
	}
	if doc.On.Push != nil {
		t.Fatal("docker-release.yml must trigger only on published releases, not raw pushes")
	}
	if doc.Permissions["packages"] != "write" {
		t.Fatalf("permissions.packages = %q, want write", doc.Permissions["packages"])
	}

	text := string(body)
	for _, needle := range []string{
		"registry: ghcr.io",
		"platforms: linux/amd64,linux/arm64",
		"push: true",
		"echo \"${IMAGE}:rc\"",
		"echo \"${IMAGE}:latest\"",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("docker-release.yml missing %q", needle)
		}
	}

	// Ensure release packaging inspection still passes alongside docker-release.yml.
	if _, err := InspectMacOSDMG(root); err != nil {
		t.Fatalf("InspectMacOSDMG broke after adding docker-release.yml: %v", err)
	}
}
