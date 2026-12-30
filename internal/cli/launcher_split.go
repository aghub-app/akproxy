package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

func isLauncher(name string) bool {
	switch name {
	case "claude", "codex", "opencode", "pi":
		return true
	default:
		return false
	}
}

type launcherSplitResult struct {
	matched        bool
	launcher       string
	leadingFlags   []string
	trailingArgs   []string
	sawHelp        bool
	sawVersion     bool
	unknownFlag    string
	missingValFlag string
}

// lookupRootFlag derives flag existence and value arity directly from
// root.PersistentFlags() and root.Flags() (-h/--help, -v/--version) without a
// duplicate hardcoded table.
func lookupRootFlag(root *cobra.Command, name string) (exists bool, takesValue bool) {
	if f := root.PersistentFlags().Lookup(name); f != nil {
		return true, f.NoOptDefVal == ""
	}
	if f := root.Flags().Lookup(name); f != nil {
		return true, f.NoOptDefVal == ""
	}
	return false, false
}

func lookupRootShorthand(root *cobra.Command, short string) (exists bool, takesValue bool) {
	if f := root.PersistentFlags().ShorthandLookup(short); f != nil {
		return true, f.NoOptDefVal == ""
	}
	if f := root.Flags().ShorthandLookup(short); f != nil {
		return true, f.NoOptDefVal == ""
	}
	return false, false
}

// splitLauncherArgs scans leading root flags derived directly from Cobra's
// FlagSets until the first positional command token or "--".
// If that command token is a pass-through launcher ({claude, codex, opencode, pi}),
// it splits leading root flags from verbatim trailing child arguments.
func splitLauncherArgs(root *cobra.Command, args []string) launcherSplitResult {
	var res launcherSplitResult
	i := 0
	for i < len(args) {
		tok := args[i]
		if tok == "--" {
			i++
			break
		}
		if strings.HasPrefix(tok, "--") && len(tok) > 2 {
			name, val, hasEq := strings.Cut(tok[2:], "=")
			exists, takesVal := lookupRootFlag(root, name)
			if !exists {
				res.unknownFlag = "--" + name
				return res
			}
			switch name {
			case "help":
				res.sawHelp = !hasEq || !isExplicitFalse(val)
			case "version":
				res.sawVersion = !hasEq || !isExplicitFalse(val)
			default:
				res.leadingFlags = append(res.leadingFlags, tok)
			}
			i++
			if takesVal && !hasEq {
				if i >= len(args) {
					res.missingValFlag = "--" + name
					return res
				}
				if name != "help" && name != "version" {
					res.leadingFlags = append(res.leadingFlags, args[i])
				}
				i++
			}
			continue
		}
		if strings.HasPrefix(tok, "-") && len(tok) > 1 {
			cluster := tok[1:]
			onlyMeta := true
			clusterNeedsNext := false
			clusterFlagName := ""
			for pos := 0; pos < len(cluster); {
				ch := cluster[pos : pos+1]
				exists, takesVal := lookupRootShorthand(root, ch)
				if !exists {
					res.unknownFlag = "-" + ch
					return res
				}
				switch ch {
				case "h":
					if pos+1 < len(cluster) && cluster[pos+1] == '=' {
						res.sawHelp = !isExplicitFalse(cluster[pos+2:])
					} else {
						res.sawHelp = true
					}
				case "v":
					if pos+1 < len(cluster) && cluster[pos+1] == '=' {
						res.sawVersion = !isExplicitFalse(cluster[pos+2:])
					} else {
						res.sawVersion = true
					}
				default:
					onlyMeta = false
				}
				if takesVal {
					if pos+1 < len(cluster) {
						// Remaining bytes in token are the flag's inline value.
						break
					}
					clusterNeedsNext = true
					clusterFlagName = "-" + ch
					break
				}
				if pos+1 < len(cluster) && cluster[pos+1] == '=' {
					break
				}
				pos++
			}
			if !onlyMeta {
				res.leadingFlags = append(res.leadingFlags, tok)
			}
			i++
			if clusterNeedsNext {
				if i >= len(args) {
					res.missingValFlag = clusterFlagName
					return res
				}
				if !onlyMeta {
					res.leadingFlags = append(res.leadingFlags, args[i])
				}
				i++
			}
			continue
		}
		// First non-flag positional token (including bare "-").
		break
	}

	if i < len(args) && isLauncher(args[i]) {
		res.matched = true
		res.launcher = args[i]
		res.trailingArgs = append([]string(nil), args[i+1:]...)
	}
	return res
}

type preParseHints struct {
	jsonOut   bool
	langVal   string
	langSet   bool
	configDir string
	verbose   bool
}

// scanPreParseHints inspects args before any pass-through launcher verb and
// before "--" so help rendering and early parse-error formatting respect
// --json, --lang, --config-dir, and --verbose even when another flag fails.
func scanPreParseHints(root *cobra.Command, args []string) preParseHints {
	var h preParseHints
	sawCommand := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			break
		}
		if !strings.HasPrefix(tok, "-") || tok == "-" {
			if !sawCommand {
				sawCommand = true
				if isLauncher(tok) {
					break
				}
			}
			continue
		}
		if strings.HasPrefix(tok, "--") && len(tok) > 2 {
			name, val, hasEq := strings.Cut(tok[2:], "=")
			exists, takesVal := lookupRootFlag(root, name)
			if !exists {
				continue
			}
			if takesVal && !hasEq {
				if i+1 < len(args) {
					i++
					val = args[i]
				} else {
					break
				}
			}
			switch name {
			case "json":
				if !hasEq || strings.EqualFold(val, "true") || val == "1" {
					h.jsonOut = true
				} else if strings.EqualFold(val, "false") || val == "0" {
					h.jsonOut = false
				}
			case "verbose":
				if !hasEq || strings.EqualFold(val, "true") || val == "1" {
					h.verbose = true
				} else if strings.EqualFold(val, "false") || val == "0" {
					h.verbose = false
				}
			case "lang":
				h.langVal = val
				h.langSet = true
			case "config-dir":
				h.configDir = strings.TrimSpace(val)
			}
		}
	}
	return h
}

func isExplicitFalse(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "false", "0", "f":
		return true
	default:
		return false
	}
}
