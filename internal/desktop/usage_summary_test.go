package desktop

import (
	"context"
	"path/filepath"
	"testing"
)

func TestResolveSubscriptionFilterAliases(t *testing.T) {
	cases := []struct {
		in     string
		wantID string
		wantOK bool
	}{
		{"", "", true},
		{"codex", "codex", true},
		{"XAI", "grok", true},
		{"github-copilot", "copilot", true},
		{"opencode", "opencode-go", true},
		{"goat", "commandcode", true},
		{"unknown-vendor", "", false},
	}
	for _, tc := range cases {
		service, ok := defaultRegistry.resolve(tc.in)
		id := ""
		if service != nil {
			id = service.id
		}
		if ok != tc.wantOK || id != tc.wantID {
			t.Fatalf("resolve(%q) = (%q, %v), want (%q, %v)", tc.in, id, ok, tc.wantID, tc.wantOK)
		}
	}
}

func TestSubscriptionUsageEmptyAndUnknownFilter(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{Root: dir, Config: filepath.Join(dir, "config.yaml"), Auth: filepath.Join(dir, "auths")}
	if err := Ensure(paths); err != nil {
		t.Fatal(err)
	}
	entries, err := (&Runtime{paths: paths}).SubscriptionUsage(context.Background(), "")
	if err != nil {
		t.Fatalf("SubscriptionUsage failed: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 entries, got %d", len(entries))
	}
	if _, err := (&Runtime{paths: paths}).SubscriptionUsage(context.Background(), "invalid-service"); err == nil {
		t.Fatal("expected error for invalid filter")
	}
}
