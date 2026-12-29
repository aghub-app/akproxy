package desktop

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func (r *Runtime) registerOpenAPIRoutes(engine *gin.Engine, _ *handlers.BaseAPIHandler, _ *config.Config) {
	if engine == nil {
		return
	}
	engine.GET("/openapi.json", r.serveOpenAPISpec)
	engine.GET("/docs", serveOpenAPIDocs)
}

func requestOrigin(c *gin.Context) string {
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	host := strings.TrimSpace(c.Request.Host)
	if host == "" {
		host = "127.0.0.1:8317"
	}
	return scheme + "://" + host
}

func sampleModelID(fallback string) string {
	reg := cliproxy.GlobalModelRegistry()
	if reg == nil {
		return fallback
	}
	for _, item := range reg.GetAvailableModels("openai") {
		if id, ok := item["id"].(string); ok && strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id)
		}
	}
	return fallback
}

func buildOpenAPISpec(origin string) map[string]any {
	model := sampleModelID("gpt-4o")
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       "akproxy Local API",
			"version":     "1.0.0",
			"description": "Local OpenAI-, Anthropic-, and Gemini-compatible proxy API served by akproxy.",
		},
		"servers": []map[string]any{
			{"url": origin, "description": "Local akproxy server"},
		},
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]any{
					"type":   "http",
					"scheme": "bearer",
				},
				"anthropicApiKey": map[string]any{
					"type": "apiKey",
					"in":   "header",
					"name": "x-api-key",
				},
			},
		},
		"paths": map[string]any{
			"/healthz": map[string]any{
				"get": map[string]any{
					"tags":        []string{"System"},
					"summary":     "Health check",
					"operationId": "healthz",
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Server is healthy",
							"content": map[string]any{
								"application/json": map[string]any{
									"example": map[string]any{"status": "ok"},
								},
							},
						},
					},
				},
			},
			"/v1/models": map[string]any{
				"get": map[string]any{
					"tags":        []string{"OpenAI"},
					"summary":     "List available models",
					"operationId": "listModels",
					"security":    []map[string]any{{"bearerAuth": []string{}}, {"anthropicApiKey": []string{}}},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Available model list",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{
										"type": "object",
										"properties": map[string]any{
											"object": map[string]any{"type": "string", "example": "list"},
											"data": map[string]any{
												"type": "array",
												"items": map[string]any{
													"type": "object",
													"properties": map[string]any{
														"id":       map[string]any{"type": "string", "example": model},
														"object":   map[string]any{"type": "string", "example": "model"},
														"owned_by": map[string]any{"type": "string"},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			"/v1/chat/completions": map[string]any{
				"post": map[string]any{
					"tags":        []string{"OpenAI"},
					"summary":     "Create chat completion",
					"operationId": "createChatCompletion",
					"security":    []map[string]any{{"bearerAuth": []string{}}},
					"requestBody": map[string]any{
						"required": true,
						"content": map[string]any{
							"application/json": map[string]any{
								"schema": map[string]any{
									"type":     "object",
									"required": []string{"model", "messages"},
									"properties": map[string]any{
										"model":  map[string]any{"type": "string", "example": model},
										"stream": map[string]any{"type": "boolean", "default": false},
										"messages": map[string]any{
											"type": "array",
											"items": map[string]any{
												"type": "object",
												"properties": map[string]any{
													"role":    map[string]any{"type": "string", "example": "user"},
													"content": map[string]any{"type": "string", "example": "Hello!"},
												},
											},
										},
									},
								},
								"example": map[string]any{
									"model":    model,
									"messages": []map[string]any{{"role": "user", "content": "Hello!"}},
								},
							},
						},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Chat completion response (JSON or SSE stream)"},
					},
				},
			},
			"/v1/responses": map[string]any{
				"post": map[string]any{
					"tags":        []string{"OpenAI"},
					"summary":     "Create response (Responses API)",
					"operationId": "createResponse",
					"security":    []map[string]any{{"bearerAuth": []string{}}},
					"requestBody": map[string]any{
						"required": true,
						"content": map[string]any{
							"application/json": map[string]any{
								"schema": map[string]any{
									"type":     "object",
									"required": []string{"model", "input"},
									"properties": map[string]any{
										"model":  map[string]any{"type": "string", "example": model},
										"input":  map[string]any{"type": "string", "example": "Hello!"},
										"stream": map[string]any{"type": "boolean", "default": false},
									},
								},
								"example": map[string]any{
									"model": model,
									"input": "Hello!",
								},
							},
						},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Responses API output"},
					},
				},
			},
			"/v1/messages": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Anthropic"},
					"summary":     "Create message (Anthropic Messages API)",
					"description": "Use your akproxy root URL (without /v1) as base_url in Anthropic SDKs.",
					"operationId": "createMessage",
					"security":    []map[string]any{{"anthropicApiKey": []string{}}, {"bearerAuth": []string{}}},
					"parameters": []map[string]any{
						{
							"name":     "anthropic-version",
							"in":       "header",
							"required": false,
							"schema":   map[string]any{"type": "string", "default": "2023-06-01"},
						},
					},
					"requestBody": map[string]any{
						"required": true,
						"content": map[string]any{
							"application/json": map[string]any{
								"schema": map[string]any{
									"type":     "object",
									"required": []string{"model", "max_tokens", "messages"},
									"properties": map[string]any{
										"model":      map[string]any{"type": "string", "example": model},
										"max_tokens": map[string]any{"type": "integer", "example": 1024},
										"stream":     map[string]any{"type": "boolean", "default": false},
										"messages": map[string]any{
											"type": "array",
											"items": map[string]any{
												"type": "object",
												"properties": map[string]any{
													"role":    map[string]any{"type": "string", "example": "user"},
													"content": map[string]any{"type": "string", "example": "Hello!"},
												},
											},
										},
									},
								},
								"example": map[string]any{
									"model":      model,
									"max_tokens": 1024,
									"messages":   []map[string]any{{"role": "user", "content": "Hello!"}},
								},
							},
						},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Anthropic message response"},
					},
				},
			},
			"/v1/messages/count_tokens": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Anthropic"},
					"summary":     "Count tokens",
					"operationId": "countTokens",
					"security":    []map[string]any{{"anthropicApiKey": []string{}}, {"bearerAuth": []string{}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Token count"},
					},
				},
			},
			"/v1/images/generations": map[string]any{
				"post": map[string]any{
					"tags":        []string{"OpenAI"},
					"summary":     "Create image generation",
					"operationId": "createImage",
					"security":    []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Generated image payload"},
					},
				},
			},
			"/v1beta/models": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Gemini"},
					"summary":     "List Gemini models",
					"operationId": "listGeminiModels",
					"security":    []map[string]any{{"bearerAuth": []string{}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Gemini-formatted model list"},
					},
				},
			},
		},
	}
}

func (r *Runtime) serveOpenAPISpec(c *gin.Context) {
	origin := r.publicURL
	if origin == "" {
		origin = requestOrigin(c)
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, buildOpenAPISpec(origin))
}

const openAPIDocsHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>akproxy API Reference</title>
  <style>
    body { margin: 0; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; }
    #fallback { display: none; max-width: 720px; margin: 48px auto; padding: 0 24px; color: #171717; line-height: 1.6; }
    #fallback a { color: inherit; }
    #fallback pre { padding: 16px; border-radius: 10px; background: #f5f5f5; overflow: auto; font-size: 13px; }
  </style>
</head>
<body>
  <div id="fallback">
    <h1>akproxy Local API</h1>
    <p>OpenAPI 3.1 schema: <a href="./openapi.json">openapi.json</a></p>
    <pre id="spec-json">Loading...</pre>
  </div>
  <script>
    function showFallback() {
      var box = document.getElementById('fallback');
      box.style.display = 'block';
      fetch('./openapi.json').then(function(r) { return r.json(); }).then(function(data) {
        document.getElementById('spec-json').textContent = JSON.stringify(data, null, 2);
      }).catch(function(err) {
        document.getElementById('spec-json').textContent = String(err);
      });
    }
  </script>
  <script id="api-reference" data-url="./openapi.json"></script>
  <script src="https://cdn.jsdelivr.net/npm/@scalar/api-reference" onerror="showFallback()"></script>
</body>
</html>`

func serveOpenAPIDocs(c *gin.Context) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "no-store")
	c.String(http.StatusOK, openAPIDocsHTML)
}
