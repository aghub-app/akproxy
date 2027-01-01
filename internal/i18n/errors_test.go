package i18n

import (
	"slices"
	"strings"
	"testing"
	"unicode"

	"akproxy/internal/desktop"
)

func TestEveryRuleAndFallback(t *testing.T) {
	for code, variants := range messages.Rules {
		if len(variants) == 0 || len(variants[len(variants)-1].When) != 0 {
			t.Fatalf("%s has no fallback", code)
		}
		for _, r := range variants {
			en := messages.English[r.Text]
			zhParams, enParams := placeholder.FindAllString(r.Text, -1), placeholder.FindAllString(en, -1)
			slices.Sort(zhParams)
			slices.Sort(enParams)
			if en == "" || strings.ContainsFunc(en, func(r rune) bool { return unicode.Is(unicode.Han, r) }) || !slices.Equal(zhParams, enParams) {
				t.Errorf("invalid translation for %s (%s)", code, r.Text)
			}
			params := map[string]string{}
			for k, v := range r.When {
				if v == "*" {
					v = "fixture"
				}
				params[k] = v
			}
			e := desktop.NewAppError(desktop.ErrorCode(code), "原始内容", "", params)
			e.Detail = "private"
			for _, english := range []bool{true, false} {
				got := Error(e, english)
				if got.Message == "" || strings.ContainsAny(got.Message, "{}") || got.Detail != "" || strings.Contains(got.Message, "原始内容") {
					t.Errorf("%s: %+v", code, got)
				}
			}
			if e.Detail != "private" {
				t.Fatal("mutated original error")
			}
		}
	}
	for code, pair := range messages.CLI {
		if pair[0] == "" || pair[1] == "" || strings.ContainsFunc(pair[1], func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
			t.Error(code)
		}
	}
}

func TestErrorInterpolationDoesNotInterpretValues(t *testing.T) {
	e := desktop.NewAppError(desktop.ErrCodePortInUse, "", desktop.FixSwitchFreePort, map[string]string{"port": "8317"})
	if Error(e, true).Message != "Port 8317 is already in use" || Error(e, false).Message != "端口 8317 已被其他程序占用" {
		t.Fatal("wrong port message")
	}
	e.Params["port"] = "{env}"
	if !strings.Contains(Error(e, true).Message, "{env}") {
		t.Fatal("interpolated user data")
	}
}
