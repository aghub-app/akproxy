// Package i18n renders the same ordered error rules as the renderer.
package i18n

import (
	_ "embed"
	"encoding/json"
	"regexp"

	"akproxy/internal/desktop"
)

//go:embed errors.json
var dictionary []byte

type rule struct {
	When map[string]string
	Text string
}

var messages struct {
	Rules   map[string][]rule
	English map[string]string
	CLI     map[string][2]string
}
var placeholder = regexp.MustCompile(`\{\w+\}`)

func init() {
	if err := json.Unmarshal(dictionary, &messages); err != nil {
		panic(err)
	}
}

func (r rule) matches(params map[string]string) bool {
	for k, v := range r.When {
		if v == "*" && params[k] == "" || v != "*" && params[k] != v {
			return false
		}
	}
	return true
}

// Error copies the public fields. Never forward raw SDK messages, causes or
// diagnostics across the control boundary.
func Error(err error, english bool) *desktop.AppError {
	e := *desktop.ClassifyError(err)
	e.Detail = ""
	code := string(e.Code)
	copy, ok := messages.CLI[code]
	if !ok {
		copy = messages.CLI["UNKNOWN"]
	}
	text := copy[0]
	if english {
		text = copy[1]
	}
	for _, r := range messages.Rules[code] {
		if r.matches(e.Params) {
			text = r.Text
			if english {
				text = messages.English[text]
			}
			break
		}
	}
	e.Message = placeholder.ReplaceAllStringFunc(text, func(s string) string { return e.Params[s[1:len(s)-1]] })
	return &e
}
