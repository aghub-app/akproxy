package desktop

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestOpenAPIRoutesServeSpecAndDocs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	(&Runtime{}).registerOpenAPIRoutes(engine, nil, nil)

	specReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9911/openapi.json", nil)
	specRec := httptest.NewRecorder()
	engine.ServeHTTP(specRec, specReq)
	if specRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /openapi.json, got %d", specRec.Code)
	}
	var spec struct {
		OpenAPI string              `json:"openapi"`
		Servers []map[string]string `json:"servers"`
		Paths   map[string]any      `json:"paths"`
	}
	if err := json.Unmarshal(specRec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("invalid openapi json: %v", err)
	}
	if spec.OpenAPI != "3.1.0" {
		t.Fatalf("unexpected openapi version: %q", spec.OpenAPI)
	}
	if len(spec.Servers) != 1 || spec.Servers[0]["url"] != "http://127.0.0.1:9911" {
		t.Fatalf("unexpected servers: %+v", spec.Servers)
	}
	for _, path := range []string{"/v1/models", "/v1/chat/completions", "/v1/responses", "/v1/messages", "/v1beta/models"} {
		if _, ok := spec.Paths[path]; !ok {
			t.Fatalf("expected path %s in openapi spec", path)
		}
	}

	docsReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9911/docs", nil)
	docsRec := httptest.NewRecorder()
	engine.ServeHTTP(docsRec, docsReq)
	if docsRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /docs, got %d", docsRec.Code)
	}
	for _, ref := range []string{`data-url="./openapi.json"`, `href="./openapi.json"`, `fetch('./openapi.json')`} {
		if !strings.Contains(docsRec.Body.String(), ref) {
			t.Errorf("expected prefix-relative schema reference %s", ref)
		}
	}
}

func TestOpenAPIUsesAdvertisedServerBehindReverseProxy(t *testing.T) {
	r := &Runtime{publicURL: "https://api.example.test:8443/relay"}
	engine := gin.New()
	r.registerOpenAPIRoutes(engine, nil, nil)
	req := httptest.NewRequest(http.MethodGet, "http://akproxy:8317/openapi.json", nil)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	var spec struct{ Servers []struct{ URL string } }
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil || len(spec.Servers) != 1 || spec.Servers[0].URL != r.publicURL {
		t.Fatalf("unexpected OpenAPI servers: %+v (%v)", spec.Servers, err)
	}
}
