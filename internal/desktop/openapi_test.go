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
	registerOpenAPIRoutes(engine, nil, nil)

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
	if !strings.Contains(docsRec.Body.String(), `data-url="/openapi.json"`) {
		t.Fatalf("expected /docs HTML to reference /openapi.json")
	}
}
