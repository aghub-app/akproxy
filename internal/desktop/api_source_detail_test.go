package desktop

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
)

func TestAPISourceDetailUsesOnlySelectedLocalSnapshot(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("reading a source must not fetch the catalog or probe the upstream")
	}))
	defer srv.Close()
	rt := newTestRuntimeWithCatalog(t, srv)
	rt.httpClient = srv.Client()
	endpoints := func(name string, ids ...string) []Endpoint {
		catalog := CatalogProvider{API: srv.URL}
		for _, id := range ids {
			catalog.Models = append(catalog.Models, CatalogModel{ID: id})
		}
		return planEndpoints(name, catalog)
	}
	first := apiSourceRecord{
		ID: "one", Page: pageCustom, TemplateID: "deepseek", Label: "DeepSeek",
		APIKey: "sk-first-private-0001", BaseURL: "https://user:password@api.deepseek.com/v1?key=hidden#secret",
		UpdatedAt: "2026-12-25T08:15:00Z", Endpoints: endpoints("one", "chat", "reasoner"),
	}
	second := first
	second.ID, second.APIKey, second.Endpoints = "two", "sk-second-private-0002", endpoints("two", "pro")
	manual := apiSourceRecord{ID: "manual", Page: pageCustom, BaseURL: srv.URL, APIKey: "test-local", Endpoints: endpoints("manual", "local")}
	subscription := apiSourceRecord{ID: "other", Page: pageCommandCode, APIKey: "test-sub", Endpoints: []Endpoint{}}
	if err := rt.saveSourcesLocked(apiSourcesFile{Version: 2, Sources: []apiSourceRecord{first, second, manual, subscription}}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(rt.sourcesPath())
	if err != nil {
		t.Fatal(err)
	}
	// Missing and expired catalogs must both work offline. The catalog's model list is unrelated.
	detail, err := rt.APISourceDetail(first.ID)
	if err != nil || detail.Doc != "" || !slices.Equal(detail.Models, first.modelIDs()) {
		t.Fatalf("uncached source: %+v, %v", detail, err)
	}
	const doc = "https://platform.deepseek.com/api-docs"
	cache := ModelsCatalogCache{Providers: map[string]CatalogProvider{
		"deepseek": {ID: "deepseek", Doc: doc, API: "https://api.deepseek.com", Models: []CatalogModel{
			{ID: "chat", Name: "DeepSeek Chat", ContextLimit: 1048576, OutputLimit: 65536, Reasoning: true, InputModalities: []string{"text", "image"}},
			{ID: "other-model", Name: "Other Model", ContextLimit: 128000},
		}},
	}}
	if err := rt.catalog.saveToDisk(cache); err != nil {
		t.Fatal(err)
	}
	for _, record := range []apiSourceRecord{second, manual, first} {
		got, err := rt.APISourceDetail(record.ID)
		if err != nil || got.Source.ID != record.ID || got.Source.KeyMask != MaskAPIKey(record.APIKey) ||
			got.Source.UpdatedAt != record.UpdatedAt || got.Source.ModelCount != len(record.modelIDs()) || !slices.Equal(got.Models, record.modelIDs()) {
			t.Fatalf("wrong snapshot for %s: %+v, %v", record.ID, got, err)
		}
		if len(got.ModelDetails) != len(record.modelIDs()) {
			t.Fatalf("expected %d modelDetails for %s, got %+v", len(record.modelIDs()), record.ID, got.ModelDetails)
		}
		if record.ID == first.ID {
			chatMeta := got.ModelDetails[0]
			if chatMeta.ID != "chat" || chatMeta.Name != "DeepSeek Chat" || chatMeta.ContextLimit != 1048576 ||
				chatMeta.OutputLimit != 65536 || !chatMeta.Reasoning || !slices.Equal(chatMeta.InputModalities, []string{"text", "image"}) {
				t.Fatalf("unexpected cached model metadata: %+v", chatMeta)
			}
			// Model without catalog metadata stays ID-only with zero fake values.
			reasonerMeta := got.ModelDetails[1]
			if reasonerMeta.ID != "reasoner" || reasonerMeta.Name != "" || reasonerMeta.ContextLimit != 0 || reasonerMeta.OutputLimit != 0 || reasonerMeta.Reasoning || len(reasonerMeta.InputModalities) != 0 {
				t.Fatalf("expected bare metadata for uncached model, got %+v", reasonerMeta)
			}
		}
		if record.TemplateID != "" {
			if got.Doc != doc || got.Source.BaseURL != "https://api.deepseek.com/v1" {
				t.Fatalf("unexpected template links: %+v", got)
			}
		} else if got.Doc != "" || got.Source.BaseURL != srv.URL {
			t.Fatalf("unexpected manual links: %+v", got)
		}
		wire, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"private", "apiKey", "bindings", "password", "hidden", "secret", "other-model"} {
			if bytes.Contains(wire, []byte(forbidden)) {
				t.Fatalf("unsafe detail included %q", forbidden)
			}
		}
	}
	for _, id := range []string{"", "other", "missing", "deepseek"} {
		if _, err := rt.APISourceDetail(id); err == nil {
			t.Fatalf("unexpected detail for %q", id)
		}
	}
	after, err := os.ReadFile(rt.sourcesPath())
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("reading a snapshot changed the stored records")
	}
}

func TestAPISourceDisplaySafety(t *testing.T) {
	const key = "sk-not-for-display-1234"
	rec := apiSourceRecord{APIKey: key, Label: "https://user:pass@example.org"}
	for raw, want := range map[string]string{
		"https://api.example.org:443/api/paas/v4?key=hidden#private": "https://api.example.org:443/api/paas/v4",
		"http://user:pass@[::1]:1234/v1":                             "http://[::1]:1234/v1",
		"https://api.example.org/" + key:                             "https://api.example.org/…",
		"https://api.example.org/token/%61bc/v1":                     "https://api.example.org/…",
		"https://" + key + ".example.org/v1":                         "",
		"javascript:alert(1)":                                        "",
		"https://":                                                   "",
		"invalid":                                                    "",
	} {
		rec.BaseURL = raw
		got := rec.toDTO()
		if got.BaseURL != want || got.Label != "" || got.KeyMask == key {
			t.Errorf("unsafe display for %q: %+v", raw, got)
		}
	}
	for _, value := range []string{key, "model/" + key, "https://user:pwd@example.org"} {
		if rec.displayText(value) != "" {
			t.Error("credential or URL visible as text")
		}
	}
	rec.BaseURL = "https://api.example.co.uk/v1"
	for _, raw := range []string{
		"", "javascript:alert(1)", "//docs.example.co.uk", "file:///tmp/doc", "http://docs.example.co.uk",
		"https://user:pass@docs.example.co.uk/", "https://docs.example.co.uk:8080/",
		"https://docs.example.co.uk/?token=private", "https://docs.example.co.uk/#secret",
		"https://docs.example.co.uk/" + key, "https://docs.example.co.uk/%2Fprivate",
		"https://elsewhere.co.uk/docs", "https://docs.example.co.uk.evil.com", "https://notexample.co.uk",
		"https://127.0.0.1/", "https://localhost", "https://evil.com\\@docs.example.co.uk",
	} {
		if doc := rec.documentationURL(raw); doc != "" {
			t.Errorf("unsafe documentation link %q", doc)
		}
	}
	const guide = "https://docs.example.co.uk/guide"
	if rec.documentationURL(guide) != guide {
		t.Error("valid documentation sibling was hidden")
	}
}
