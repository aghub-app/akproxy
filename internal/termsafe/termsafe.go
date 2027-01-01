// Package termsafe sanitizes untrusted external text before it is written to a
// terminal, stripping C0/C1 control characters and ANSI/ECMA-48 escape
// sequences (CSI, OSC, DCS, SOS, PM, APC, and single-shift/two-byte ESC
// sequences) to prevent OSC 52 clipboard injection and cursor/screen spoofing.
package termsafe

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text returns s with ANSI/ECMA-48 escape sequences, C0/C1 control characters,
// BEL, CR, and DEL removed while preserving safe UTF-8 text, '\n', and '\t'.
func Text(s string) string {
	if isCleanText(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c == 0x1b {
			i += skipESC(s[i:])
			continue
		}
		if c < 0x80 {
			if c == '\n' || c == '\t' || (c >= 0x20 && c != 0x7f) {
				b.WriteByte(c)
			}
			i++
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && w == 1 {
			// Replace raw invalid bytes (e.g. raw 0x9b) so they cannot be
			// interpreted as 8-bit C1 controls by non-UTF-8 terminals.
			b.WriteRune(utf8.RuneError)
			i++
			continue
		}
		if n := skipC1Sequence(s[i:], r, w); n > 0 {
			i += n
			continue
		}
		if !isDroppedControl(r) {
			b.WriteString(s[i : i+w])
		}
		i += w
	}
	return b.String()
}

// Line returns s sanitized as a single line of text: everything Text strips is
// removed, and newlines, tabs, Unicode line/paragraph separators, and runs of
// whitespace are collapsed into single spaces with leading/trailing space
// trimmed.
func Line(s string) string {
	cleaned := Text(s)
	fields := strings.FieldsFunc(cleaned, isLineSpace)
	return strings.Join(fields, " ")
}

func isLineSpace(r rune) bool {
	return unicode.IsSpace(r) || r == '\u2028' || r == '\u2029'
}

func isDroppedControl(r rune) bool {
	return r != '\n' && r != '\t' && unicode.IsControl(r)
}

func isCleanText(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 0x20 && c != '\n' && c != '\t') || c == 0x7f || c == 0xc2 {
			return false
		}
	}
	return utf8.ValidString(s)
}

// skipESC returns the byte length of the 7-bit ESC sequence starting at s[0] == 0x1b.
func skipESC(s string) int {
	if len(s) < 2 {
		return 1
	}
	switch s[1] {
	case '[': // CSI: ESC [ params intermediates final
		return 2 + skipCSIBody(s[2:])
	case ']': // OSC: ESC ] ... (BEL | ESC \ | 8-bit ST)
		return 2 + skipStringBody(s[2:], true)
	case 'P', 'X', '^', '_': // DCS, SOS, PM, APC: ... (ESC \ | 8-bit ST)
		return 2 + skipStringBody(s[2:], false)
	default:
		// nF sequences: ESC (intermediate 0x20..0x2f)* (final 0x30..0x7e)
		// or 2-byte Fp/Fe/Fs sequences: ESC (0x30..0x7e)
		j := 1
		for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
			j++
		}
		if j < len(s) && s[j] >= 0x30 && s[j] <= 0x7e {
			return j + 1
		}
		// Lone or malformed ESC: drop only ESC so following text/controls are processed.
		return 1
	}
}

// skipC1Sequence returns the byte length of an 8-bit C1 introducer sequence
// starting at rune r (encoded in w bytes), or 0 if r is not an introducer.
func skipC1Sequence(s string, r rune, w int) int {
	switch r {
	case 0x9b: // 8-bit CSI
		return w + skipCSIBody(s[w:])
	case 0x9d: // 8-bit OSC
		return w + skipStringBody(s[w:], true)
	case 0x90, 0x98, 0x9e, 0x9f: // 8-bit DCS, SOS, PM, APC
		return w + skipStringBody(s[w:], false)
	default:
		return 0
	}
}

// skipCSIBody skips ECMA-48 CSI parameter bytes (0x30..0x3f), intermediate
// bytes (0x20..0x2f), and final byte (0x40..0x7e).
func skipCSIBody(s string) int {
	i := 0
	for i < len(s) && s[i] >= 0x30 && s[i] <= 0x3f {
		i++
	}
	for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
		i++
	}
	if i < len(s) && s[i] >= 0x40 && s[i] <= 0x7e {
		i++
	}
	return i
}

// skipStringBody skips an OSC/DCS/SOS/PM/APC payload until ST (ESC \ or U+009C),
// optional BEL (for OSC), CAN/SUB abort, another ESC/C1 control, or EOF.
func skipStringBody(s string, allowBEL bool) int {
	for i := 0; i < len(s); {
		c := s[i]
		if allowBEL && c == 0x07 {
			return i + 1
		}
		if c == 0x18 || c == 0x1a { // CAN / SUB abort sequence
			return i + 1
		}
		if c == 0x1b {
			if i+1 < len(s) && s[i+1] == '\\' { // 7-bit ST (ESC \)
				return i + 2
			}
			// Another ESC restarts escape parsing in the outer loop.
			return i
		}
		if c >= 0x80 {
			r, w := utf8.DecodeRuneInString(s[i:])
			if r == 0x9c { // 8-bit ST (U+009C)
				return i + w
			}
			if r >= 0x80 && r <= 0x9f {
				// Another C1 control aborts/restarts in the outer loop.
				return i
			}
			i += w
			continue
		}
		i++
	}
	return len(s)
}
