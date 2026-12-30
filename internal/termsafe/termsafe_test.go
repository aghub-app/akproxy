package termsafe

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestTextPreservesSafeContent(t *testing.T) {
	cases := []string{
		"",
		"plain ascii 123 !@#$%^&*()",
		"line1\n\tindented\nline3",
		"中文测试 🚀 café 25°C © — em-dash",
		"user@example.com (Pro Plan)",
	}
	for _, tc := range cases {
		if got := Text(tc); got != tc {
			t.Errorf("Text(%q) = %q, want unchanged", tc, got)
		}
	}
}

func TestTextStripsEscapeSequencesAndControls(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"sgr_color", "\x1b[31;1merror\x1b[0m", "error"},
		{"csi_cursor_spoof", "\x1b[2J\x1b[H\x1b[10;5Hspoofed", "spoofed"},
		{"csi_private_mode", "\x1b[?25lhidden\x1b[?25h", "hidden"},
		{"csi_intermediate", "\x1b[2 qok", "ok"},
		{"csi_8bit_c1", "\u009b31mred\u009b0m", "red"},
		{"csi_truncated", "before\x1b[31;1", "before"},
		{"osc52_bel", "\x1b]52;c;cHduZWQ=\x07safe", "safe"},
		{"osc52_st_7bit", "\x1b]52;c;cHduZWQ=\x1b\\safe", "safe"},
		{"osc52_st_8bit", "\x1b]52;c;cHduZWQ=\u009csafe", "safe"},
		{"osc52_unterminated", "before\x1b]52;c;cHduZWQ=", "before"},
		{"osc_title_8bit", "\u009d0;fake title\x07ok", "ok"},
		{"osc8_hyperlink", "\x1b]8;;https://evil.example\x07click\x1b]8;;\x07", "click"},
		{"osc_interrupted_by_csi", "\x1b]0;unclosed\x1b[31mhi", "hi"},
		{"dcs_7bit", "a\x1bP+q544e\x1b\\b", "ab"},
		{"dcs_8bit", "a\u0090payload\u009cb", "ab"},
		{"sos_7bit", "a\x1bXsecret\x1b\\b", "ab"},
		{"sos_8bit", "a\u0098secret\u009cb", "ab"},
		{"pm_7bit", "a\x1b^private\x1b\\b", "ab"},
		{"pm_8bit", "a\u009eprivate\u009cb", "ab"},
		{"apc_7bit", "a\x1b_G=1;data\x1b\\b", "ab"},
		{"apc_8bit", "a\u009fG=1;data\u009cb", "ab"},
		{"esc_charset_nf", "a\x1b(Bb\x1b#8c", "abc"},
		{"esc_ris_and_cursor", "a\x1bcb\x1b7\x1b8d", "abd"},
		{"esc_trailing", "abc\x1b", "abc"},
		{"esc_before_newline", "a\x1b\nb", "a\nb"},
		{"c0_controls", "a\x00\x01\x02\x07\x08\x0b\x0c\x0e\x0f\x1fb", "ab"},
		{"cr_and_crlf", "line1\r\nline2\roverwrite", "line1\nline2overwrite"},
		{"del_char", "ab\x7fcd", "abcd"},
		{"c1_controls", "a\u0080\u0085\u009cb", "ab"},
		{"mixed_utf8_and_ansi", "\x1b]52;c;YWJj\x07用户\x1b[32m正常\x1b[0m\r\n\t第二行", "用户正常\n\t第二行"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Text(tc.in)
			if got != tc.want {
				t.Errorf("Text(%q) = %q, want %q", tc.in, got, tc.want)
			}
			assertTextSafe(t, got)
		})
	}
}

func TestTextInvalidUTF8RawC1Byte(t *testing.T) {
	// Raw 0x9b is invalid UTF-8 and could act as 8-bit CSI on non-UTF-8 terminals.
	got := Text("ok\x9b31m")
	if !utf8.ValidString(got) {
		t.Fatalf("Text returned invalid UTF-8: %q", got)
	}
	if strings.ContainsRune(got, 0x9b) || strings.Contains(got, "\x9b") {
		t.Fatalf("raw 0x9b survived sanitization: %q", got)
	}
	assertTextSafe(t, got)
}

func TestLineCollapsesWhitespaceAndStripsEscapes(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"only_whitespace", " \t\n\r\n ", ""},
		{"plain", "  hello   world  ", "hello world"},
		{"newlines_and_tabs", "line1\n\tline2\r\nline3", "line1 line2 line3"},
		{"unicode_separators", "first\u2028second\u2029third", "first second third"},
		{"ansi_and_newline_spoof", "\x1b[31malice@example.com\x1b[0m\n\x1b]52;c;evil\x07bob", "alice@example.com bob"},
		{"utf8_preserved", "  订阅计划\tPro\n中文  ", "订阅计划 Pro 中文"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Line(tc.in)
			if got != tc.want {
				t.Errorf("Line(%q) = %q, want %q", tc.in, got, tc.want)
			}
			assertLineSafe(t, got)
		})
	}
}

func assertTextSafe(t *testing.T, s string) {
	t.Helper()
	if !utf8.ValidString(s) {
		t.Fatalf("invalid UTF-8 in %q", s)
	}
	for _, r := range s {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			t.Fatalf("control rune %U survived in %q", r, s)
		}
	}
}

func assertLineSafe(t *testing.T, s string) {
	t.Helper()
	if !utf8.ValidString(s) {
		t.Fatalf("invalid UTF-8 in %q", s)
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			t.Fatalf("forbidden rune %U survived in Line output %q", r, s)
		}
	}
}
