package desktop

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestControlShortKeyMask(t *testing.T) {
	for _, key := range []string{"a", "abc", "abcdefgh", "abcdefghi", "123456789012345", strings.Repeat("界", 15)} {
		entry := ClientKeyEntry{Key: key}
		masked := describeKey(entry, 0, false)
		if masked.Value != "" || masked.Mask != "••••••••" {
			t.Errorf("short key exposed at length %d", len([]rune(key)))
		}
		if describeKey(entry, 0, true).Value != key {
			t.Error("explicit reveal lost key")
		}
	}
	const long = "1234567890123456"
	if describeKey(ClientKeyEntry{Key: long}, 0, false).Mask != MaskAPIKey(long) {
		t.Error("long key mask changed")
	}
}

func TestControlURLAuthority(t *testing.T) {
	for _, authority := range []string{"user@host.test", "first.test%40second.test", "first.test%2540second.test", "host.test%25", "host.test:", "host.test:65536", ":443", "[bad]"} {
		raw := "https://" + authority + "/v1"
		if _, err := ParsePublicURL(raw); err == nil || strings.Contains(err.Error(), authority) {
			t.Errorf("public URL accepted or echoed %q", authority)
		}
		if _, err := NormalizeCustomBaseURL(raw); err == nil || strings.Contains(err.Error(), authority) {
			t.Errorf("custom URL accepted or echoed %q", authority)
		}
	}
	for _, authority := range []string{"host.test:8443", "[::1]:8443", "例子.test"} {
		base, err := ParsePublicURL("https://" + authority + "/a%40b/v1")
		u, parseErr := url.Parse(base)
		if err != nil || parseErr != nil || u.User != nil || u.Host != authority || u.Path != "/a@b" {
			t.Errorf("changed valid authority %q", authority)
		}
	}
}

func TestFindAvailablePortBracketedIPv6(t *testing.T) {
	busy, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	defer busy.Close()
	port, err := findAvailablePort("[::1]", busy.Addr().(*net.TCPAddr).Port)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
}
