package plugins

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// A gateway's JS Number cannot distinguish e.g. 9007199254740993 from
// 9007199254740992. Restore integer literals on the same path only when
// the hook returned exactly the rounded value. Do not touch strings or
// substitute globally (two different IDs can round to the same number).
func restoreIntegers(before, after []byte) []byte {
	digits := 0
	for _, b := range before {
		if b < '0' || b > '9' {
			digits = 0
			continue
		}
		digits++
		if digits >= 16 {
			break
		}
	}
	if digits < 16 {
		return after
	}
	decode := func(b []byte) any {
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		var v any
		if d.Decode(&v) != nil {
			return nil
		}
		return v
	}
	old, out := decode(before), decode(after)
	changed := false
	var restore func(any, any) any
	restore = func(a, b any) any {
		switch n := a.(type) {
		case map[string]any:
			if m, ok := b.(map[string]any); ok {
				for k, v := range m {
					m[k] = restore(n[k], v)
				}
			}
		case []any:
			if m, ok := b.([]any); ok {
				for i := 0; i < min(len(n), len(m)); i++ {
					m[i] = restore(n[i], m[i])
				}
			}
		case json.Number:
			v, ok := b.(json.Number)
			if !ok || n == v || len(n) < 16 || strings.ContainsAny(string(n), ".eE") {
				return b
			}
			f, err := n.Float64()
			if err == nil && (f >= 1<<53 || f <= -(1<<53)) {
				format := byte('f')
				if f >= 1e21 || f <= -1e21 {
					format = 'e'
				}
				if string(v) == strconv.FormatFloat(f, format, -1, 64) {
					changed = true
					return n
				}
			}
		}
		return b
	}
	out = restore(old, out)
	if changed {
		if b, err := json.Marshal(out); err == nil {
			return b
		}
	}
	return after
}
