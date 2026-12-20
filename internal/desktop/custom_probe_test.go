package desktop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeCustomBaseURL(t *testing.T) {
	cases := []struct {
		name             string
		input            string
		wantClean        string
		wantOpenAI       []string
		wantAnthropic    string
		wantHintAnthrop  bool
		wantErr          bool
	}{
		{
			name:          "bare remote host adds https and v1 candidate",
			input:         "  api.example.com  ",
			wantClean:     "https://api.example.com",
			wantOpenAI:    []string{"https://api.example.com/v1", "https://api.example.com"},
			wantAnthropic: "https://api.example.com",
		},
		{
			name:          "localhost adds http",
			input:         "localhost:8080/",
			wantClean:     "http://localhost:8080",
			wantOpenAI:    []string{"http://localhost:8080/v1", "http://localhost:8080"},
			wantAnthropic: "http://localhost:8080",
		},
		{
			name:          "127.0.0.1 adds http",
			input:         "127.0.0.1:11434/v1/",
			wantClean:     "http://127.0.0.1:11434/v1",
			wantOpenAI:    []string{"http://127.0.0.1:11434/v1"},
			wantAnthropic: "http://127.0.0.1:11434",
		},
		{
			name:          "strips pasted chat completions",
			input:         "https://gateway.example.com/v1/chat/completions?foo=bar#hash",
			wantClean:     "https://gateway.example.com/v1",
			wantOpenAI:    []string{"https://gateway.example.com/v1"},
			wantAnthropic: "https://gateway.example.com",
		},
		{
			name:            "strips pasted anthropic messages and sets hint",
			input:           "https://claude-proxy.example.com/v1/messages/",
			wantClean:       "https://claude-proxy.example.com/v1",
			wantOpenAI:      []string{"https://claude-proxy.example.com/v1"},
			wantAnthropic:   "https://claude-proxy.example.com",
			wantHintAnthrop: true,
		},
		{
			name:          "preserves custom versioned path",
			input:         "https://open.bigmodel.cn/api/paas/v4/chat/completions",
			wantClean:     "https://open.bigmodel.cn/api/paas/v4",
			wantOpenAI:    []string{"https://open.bigmodel.cn/api/paas/v4"},
			wantAnthropic: "https://open.bigmodel.cn/api/paas/v4",
		},
		{
			name:    "empty rejected",
			input:   "   ",
			wantErr: true,
		},
		{
			name:    "non-http scheme rejected",
			input:   "ftp://example.com",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeCustomBaseURL(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got nil", tc.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.input, err)
			}
			if got.CleanBase != tc.wantClean {
				t.Errorf("CleanBase = %q, want %q", got.CleanBase, tc.wantClean)
			}
			if !slices.Equal(got.OpenAICandidates, tc.wantOpenAI) {
				t.Errorf("OpenAICandidates = %v, want %v", got.OpenAICandidates, tc.wantOpenAI)
			}
			if got.AnthropicBase != tc.wantAnthropic {
				t.Errorf("AnthropicBase = %q, want %q", got.AnthropicBase, tc.wantAnthropic)
			}
			if got.HintAnthropic != tc.wantHintAnthrop {
				t.Errorf("HintAnthropic = %v, want %v", got.HintAnthropic, tc.wantHintAnthrop)
			}
		})
	}
}

func TestProbeCustomEndpointProtocolsAndConcurrency(t *testing.T) {
	t.Run("pure OpenAI endpoint", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/models" && r.Header.Get("Authorization") == "Bearer sk-openai" {
				_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"},{"id":"o3-mini"}]}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()

		res, err := ProbeCustomEndpoint(context.Background(), srv.Client(), "sk-openai", srv.URL+"/v1/chat/completions")
		if err != nil {
			t.Fatalf("ProbeCustomEndpoint failed: %v", err)
		}
		if res.Protocol != protocolOpenAI {
			t.Fatalf("Protocol = %q, want %q", res.Protocol, protocolOpenAI)
		}
		if res.BaseURL != srv.URL+"/v1" {
			t.Fatalf("BaseURL = %q, want %q", res.BaseURL, srv.URL+"/v1")
		}
		if !slices.Equal(res.Models, []string{"gpt-4o", "o3-mini"}) {
			t.Fatalf("Models = %v", res.Models)
		}
	})

	t.Run("pure Anthropic endpoint", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/models" && r.Header.Get("x-api-key") == "sk-ant" && r.Header.Get("anthropic-version") != "" {
				_, _ = w.Write([]byte(`{"data":[{"id":"claude-sonnet-4-5"}]}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()

		res, err := ProbeCustomEndpoint(context.Background(), srv.Client(), "sk-ant", srv.URL+"/v1")
		if err != nil {
			t.Fatalf("ProbeCustomEndpoint failed: %v", err)
		}
		if res.Protocol != protocolAnthropic {
			t.Fatalf("Protocol = %q, want %q", res.Protocol, protocolAnthropic)
		}
		// CLIProxyAPI ClaudeExecutor appends /v1/messages, so /v1 must be stripped.
		if res.BaseURL != srv.URL {
			t.Fatalf("BaseURL = %q, want %q", res.BaseURL, srv.URL)
		}
		if !slices.Equal(res.Models, []string{"claude-sonnet-4-5"}) {
			t.Fatalf("Models = %v", res.Models)
		}
	})

	t.Run("dual protocol runs concurrently and respects messages hint", func(t *testing.T) {
		var inFlight atomic.Int32
		var maxConcurrent atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cur := inFlight.Add(1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(40 * time.Millisecond)
			inFlight.Add(-1)
			_, _ = w.Write([]byte(`{"data":[{"id":"model-a"}]}`))
		}))
		defer srv.Close()

		resDefault, err := ProbeCustomEndpoint(context.Background(), srv.Client(), "sk-dual", srv.URL+"/v1")
		if err != nil {
			t.Fatalf("dual default failed: %v", err)
		}
		if resDefault.Protocol != protocolOpenAI {
			t.Fatalf("dual default Protocol = %q, want openai", resDefault.Protocol)
		}
		if maxConcurrent.Load() < 2 {
			t.Fatalf("expected concurrent OpenAI + Anthropic probes, maxConcurrent=%d", maxConcurrent.Load())
		}

		resHint, err := ProbeCustomEndpoint(context.Background(), srv.Client(), "sk-dual", srv.URL+"/v1/messages")
		if err != nil {
			t.Fatalf("dual hint failed: %v", err)
		}
		if resHint.Protocol != protocolAnthropic {
			t.Fatalf("dual /messages hint Protocol = %q, want anthropic", resHint.Protocol)
		}
	})

	t.Run("rejects empty model list", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":[]}`))
		}))
		defer srv.Close()

		_, err := ProbeCustomEndpoint(context.Background(), srv.Client(), "sk-empty", srv.URL)
		if err == nil || !strings.Contains(err.Error(), "未探测到可用模型") {
			t.Fatalf("expected empty model rejection error, got: %v", err)
		}
	})

	t.Run("surfaces auth failure", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()

		_, err := ProbeCustomEndpoint(context.Background(), srv.Client(), "sk-bad", srv.URL)
		if err == nil || !strings.Contains(err.Error(), "401") {
			t.Fatalf("expected 401 auth error, got: %v", err)
		}
	})
}
