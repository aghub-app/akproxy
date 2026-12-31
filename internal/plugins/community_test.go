package plugins

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const sampleProviders = `agnes agnes-code agy-cli agy-tui astudio atomcode autoclaw bailucode catpaw cline cloudflare-workers-ai codearts colab comate commandcode copilot cursor deveco devin doubao-work elevenlabs factory gcp-ai gemini-acp-opencode gemini-decision gemini-web grok gumloop inferyard inkstone joycode kimi-work kiro loomy magnific-api mclaw meoo mimo minimax minimax-design-auth mistral-vibe mobook nous omp-pass openai-decisions opendesign orcaterm qoder qwen-token-plan-cookie raccoon river sakana sap-aicore sensenova stepcode stepfun-studio sub2api-account subq tabbit trae v0 warp workbuddy zcode zed zen-free`

func TestCommunity(t *testing.T) {
	needEngine(t)
	root := os.Getenv("AK_TEST_PACKAGES")
	if root == "" {
		t.Skip("point AK_TEST_PACKAGES at the pinned community packages/")
	}
	ctx := t.Context()
	good, total := 0, 0
	for _, name := range strings.Fields(sampleProviders) {
		s, _ := New(ctx, t.TempDir(), nil, nil)
		err := s.InstallLocal(ctx, filepath.Join(root, name), Grant{Trusted: true})
		total++
		if err != nil || len(s.Snapshot().Providers()) == 0 {
			t.Log("provider unavailable", name, err)
		} else {
			good++
		}
	}
	t.Logf("providers initialized %d/%d", good, total)
	if good != 66 {
		t.Errorf("expected 66 initializations")
	}
	paths, _ := filepath.Glob(filepath.Join(root, "*", "cases.json"))
	good, total = 0, 0
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var cases []struct {
			Name                             string
			Options                          any
			Ctx                              map[string]any
			Request, Response, Expect, Reply json.RawMessage
			WantRequest                      json.RawMessage `json:"expect_request"`
			WantResponse                     json.RawMessage `json:"expect_response"`
			Provider                         *Target
			Reject                           *Reject
			Status                           int
			Events                           []struct {
				Event string
				Data  json.RawMessage
			}
			WantEvents []json.RawMessage `json:"expect_events"`
		}
		if json.Unmarshal(b, &cases) != nil {
			t.Fatal(p)
		}
		s, _ := New(ctx, t.TempDir(), nil, nil)
		if err := s.InstallLocal(ctx, filepath.Dir(p), Grant{Trusted: true}); err != nil {
			t.Fatal(p, err)
		}
		for _, c := range cases {
			total++
			info := object{"protocol": "anthropic", "model": "", "path": "", "stream": false}
			for k, v := range c.Ctx {
				info[k] = v
			}
			r := s.Snapshot().Begin(info)
			v := *r.stages[0].v
			v.Options = json.RawMessage(encode(c.Options))
			r.stages[0].v = &v
			pass := true
			if c.Request != nil {
				o := r.Request(ctx, c.Request)
				if c.Reject != nil {
					pass = o.Reject != nil && o.Reject.Status == c.Reject.Status && strings.Contains(o.Reject.Message, c.Reject.Message)
				} else {
					if c.Provider != nil {
						o = r.Attempt(ctx, *c.Provider, "", o.Data)
					}
					pass = o.Reject == nil && same(o.Data, c.WantRequest, c.Request)
				}
			}
			if c.Status == 0 {
				c.Status = 200
			}
			idx := 0
			for i, e := range c.Events {
				o := Outcome{Data: e.Data}
				if !bytes.HasPrefix(e.Data, []byte{'"'}) {
					o = r.Event(ctx, e.Data, e.Event, c.Status)
				}
				if o.Drop {
					continue
				}
				want := e.Data
				if c.WantEvents != nil {
					if idx >= len(c.WantEvents) {
						pass = false
						break
					}
					want = c.WantEvents[idx]
				} else if idx != i {
					pass = false
				}
				pass = pass && same(o.Data, want, nil)
				idx++
			}
			if c.WantEvents != nil {
				pass = pass && idx == len(c.WantEvents)
			} else {
				pass = pass && idx == len(c.Events)
			}
			if c.Response != nil {
				pass = pass && same(r.Response(ctx, c.Response, c.Status), c.WantResponse, c.Response)
			}
			r.Close()
			if pass {
				good++
			} else {
				t.Errorf("%s: %s", filepath.Base(filepath.Dir(p)), c.Name)
			}
		}
	}
	t.Logf("gateway %d/%d across %d packages", good, total, len(paths))
	if total != 489 {
		t.Fatalf("unexpected corpus %d", total)
	}
}
func same(x, want, fallback json.RawMessage) bool {
	if want == nil {
		want = fallback
	}
	var a, b any
	return json.Unmarshal(x, &a) == nil && json.Unmarshal(want, &b) == nil && reflect.DeepEqual(a, b)
}

// These packages have rewrite entries but no cases.json. A page server must
// stay off, and a conditional provider may expose no account by default.
func TestCommunityCompanions(t *testing.T) {
	needEngine(t)
	root := os.Getenv("AK_TEST_PACKAGES")
	if root == "" {
		t.Skip("set AK_TEST_PACKAGES")
	}
	for _, dir := range []string{"required-array", "agentcompass", "company-guard"} {
		t.Run(dir, func(t *testing.T) {
			s, err := New(t.Context(), t.TempDir(), nil, nil)
			check(t, err)
			check(t, s.InstallLocal(t.Context(), filepath.Join(root, dir), Grant{Trusted: true}))
			if !s.Snapshot().HasGateways() || len(s.Snapshot().Providers()) != 0 {
				t.Fatal("wrong plugin category")
			}
		})
	}
}
