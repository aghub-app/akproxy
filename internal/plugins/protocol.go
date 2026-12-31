package plugins

import (
	"strconv"
	"strings"

	"github.com/MoeForge/moego/ojson"
)

// Protocol is selected once, from the same snapshot used by the loader.
type Protocol string

const (
	Chat      Protocol = "chat"
	Messages  Protocol = "messages"
	Responses Protocol = "responses"
	Gemini    Protocol = "gemini"
)

func (p Provider) modelRoute(key string) (modelAPI, Protocol) {
	a, found := p.apis[key]
	if !found {
		a = p.StaticAPIs[key]
	}
	if a.ID == "" {
		a.ID = key
	}
	if a.NPM == "" {
		a.NPM = p.NPM
	}
	switch a.NPM {
	case "@ai-sdk/anthropic", "@ai-sdk/google-vertex/anthropic":
		return a, Messages
	case "@ai-sdk/openai", "@ai-sdk/azure":
		return a, Responses
	case "@ai-sdk/google":
		return a, Gemini
	}
	if a.NPM == "@ai-sdk/github-copilot" || strings.HasPrefix(p.ID, "github-copilot") {
		if n, ok := strings.CutPrefix(a.ID, "gpt-"); ok && !strings.HasPrefix(n, "5-mini") {
			n, _, _ = strings.Cut(n, "-")
			n, _, _ = strings.Cut(n, ".")
			if ver, _ := strconv.Atoi(n); ver >= 5 {
				return a, Responses
			}
		}
	}
	return a, Chat
}

func (p Provider) Protocol(key string) Protocol {
	_, proto := p.modelRoute(key)
	return proto
}

// Preserve the translated JSON as a string until the plugin's fetch. Parsing
// and stringifying it in JS would round tool arguments even without a hook.
func (p Provider) prepare(body []byte, info *RequestInfo) (object, error) {
	if info.ModelKey == "" {
		info.ModelKey = ojson.GetBytesNoCopy(body, "model").String()
	}
	a, proto := p.modelRoute(info.ModelKey)
	stream := info.Stream || ojson.GetBytesNoCopy(body, "stream").Bool()
	var err error
	if proto == Gemini {
		body, err = ojson.DeleteBytes(body, "model")
		if err == nil {
			body, err = ojson.DeleteBytes(body, "stream")
		}
	} else {
		body, err = ojson.SetBytes(body, "model", a.ID)
		if err == nil && info.ReasoningEffort != "" && proto == Chat {
			body, err = ojson.SetBytes(body, "reasoning_effort", info.ReasoningEffort)
		}
		if err == nil && info.ReasoningEffort != "" && proto == Responses {
			body, err = ojson.SetBytes(body, "reasoning.effort", info.ReasoningEffort)
		}
	}
	if err != nil {
		return nil, Invalid
	}
	return object{"op": "execute", "body": string(body), "info": info, "apis": p.apis, "protocol": proto, "stream": stream}, nil
}
