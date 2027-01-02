package cli

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestLogPathOutput(t *testing.T) {
	isolatedCLI(t)
	const path = " my  profile\u00a0\t/akproxy.log"
	const raw = "\x1b[31m" + path + "\x1b[0m\n\u2028\u2029extra"
	serveCLI(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(raw)
	})
	if got := invoke(t, 0, "log", "--path"); got != path+"   extra\n" {
		t.Fatalf("log path = %q", got)
	}
	var decoded string
	got := invoke(t, 0, "logs", "--path", "--json")
	if err := json.Unmarshal([]byte(got), &decoded); err != nil || decoded != raw {
		t.Fatalf("JSON log path = %q, %v", got, err)
	}
}
