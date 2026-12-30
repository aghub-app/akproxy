package cli

import (
	"strconv"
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
	hasFirstPos    bool
	firstPos       string
	leadingFlags   []string
	trailingArgs   []string
	sawHelp        bool
	sawVersion     bool
	unknownFlag    string
	missingValFlag string
	invalidFlag    string
	invalidVal     string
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

func lookupAnyCommandFlag(cmd *cobra.Command, name string) (exists bool, takesValue bool) {
	if f := cmd.Flags().Lookup(name); f != nil {
		return true, f.NoOptDefVal == ""
	}
	if f := cmd.PersistentFlags().Lookup(name); f != nil {
		return true, f.NoOptDefVal == ""
	}
	for _, sub := range cmd.Commands() {
		if ok, tv := lookupAnyCommandFlag(sub, name); ok {
			return true, tv
		}
	}
	return false, false
}

func lookupAnyCommandShorthand(cmd *cobra.Command, short string) (exists bool, takesValue bool) {
	if f := cmd.Flags().ShorthandLookup(short); f != nil {
		return true, f.NoOptDefVal == ""
	}
	if f := cmd.PersistentFlags().ShorthandLookup(short); f != nil {
		return true, f.NoOptDefVal == ""
	}
	for _, sub := range cmd.Commands() {
		if ok, tv := lookupAnyCommandShorthand(sub, short); ok {
			return true, tv
		}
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
				if hasEq {
					b, err := strconv.ParseBool(val)
					if err != nil {
						res.invalidFlag = "--help"
						res.invalidVal = val
						return res
					}
					res.sawHelp = b
				} else {
					res.sawHelp = true
				}
			case "version":
				if hasEq {
					b, err := strconv.ParseBool(val)
					if err != nil {
						res.invalidFlag = "--version"
						res.invalidVal = val
						return res
					}
					res.sawVersion = b
				} else {
					res.sawVersion = true
				}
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
						rawVal := cluster[pos+2:]
						b, err := strconv.ParseBool(rawVal)
						if err != nil {
							res.invalidFlag = "-h"
							res.invalidVal = rawVal
							return res
						}
						res.sawHelp = b
					} else {
						res.sawHelp = true
					}
				case "v":
					if pos+1 < len(cluster) && cluster[pos+1] == '=' {
						rawVal := cluster[pos+2:]
						b, err := strconv.ParseBool(rawVal)
						if err != nil {
							res.invalidFlag = "-v"
							res.invalidVal = rawVal
							return res
						}
						res.sawVersion = b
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
		// First non-flag positional token (including bare "-" or "").
		break
	}

	if i < len(args) {
		res.hasFirstPos = true
		res.firstPos = args[i]
		if isLauncher(args[i]) {
			res.matched = true
			res.launcher = args[i]
			res.trailingArgs = append([]string(nil), args[i+1:]...)
		}
	}
	return res
}

// findUnconsumedTestFlag detects Go -test.* / --test.* flags on non-launcher
// invocations before "--" so Cobra/pflag's testing-flag quirk can never silently
// ignore unknown -test.* tokens.
func findUnconsumedTestFlag(root *cobra.Command, args []string) string {
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			return ""
		}
		if strings.HasPrefix(tok, "-test.") || strings.HasPrefix(tok, "--test.") {
			return tok
		}
		if strings.HasPrefix(tok, "--") && len(tok) > 2 {
			name, _, hasEq := strings.Cut(tok[2:], "=")
			if exists, takesVal := lookupAnyCommandFlag(root, name); exists && takesVal && !hasEq {
				i++
			}
			continue
		}
		if strings.HasPrefix(tok, "-") && len(tok) == 2 {
			if exists, takesVal := lookupAnyCommandShorthand(root, tok[1:]); exists && takesVal {
				i++
			}
		}
	}
	return ""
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
				if !hasEq {
					h.jsonOut = true
				} else if b, err := strconv.ParseBool(val); err == nil {
					h.jsonOut = b
				}
			case "verbose":
				if !hasEq {
					h.verbose = true
				} else if b, err := strconv.ParseBool(val); err == nil {
					h.verbose = b
				}
			case "lang":
				h.langVal = val
				h.langSet = true
			case "config-dir":
				if strings.TrimSpace(val) != "" {
					h.configDir = val
				}
			}
		}
	}
	return h
}

// isFastPathInvocation reports whether args targets a fast-path command or
// root meta flag (--help/-h, --version/-v, help, version, completion,
// completions, __complete, __completeNoDesc, or healthcheck with
// --url/--port/--admin) that must never invoke os.UserConfigDir(), even on
// early flag-parse errors.
func isFastPathInvocation(root *cobra.Command, args []string) bool {
	var firstCmd string
	sawPort := false
	sawHealthFastFlag := false
	sawMetaFastFlag := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			break
		}
		if strings.HasPrefix(tok, "--") && len(tok) > 2 {
			name, val, hasEq := strings.Cut(tok[2:], "=")
			switch name {
			case "help", "version":
				sawMetaFastFlag = true
			case "port":
				sawPort = true
			case "url":
				sawHealthFastFlag = true
			case "admin":
				if !hasEq {
					sawHealthFastFlag = true
				} else if b, err := strconv.ParseBool(val); err == nil && b {
					sawHealthFastFlag = true
				}
			}
			if exists, takesVal := lookupAnyCommandFlag(root, name); exists && takesVal && !hasEq {
				i++
			}
			continue
		}
		if strings.HasPrefix(tok, "-") && len(tok) > 1 {
			cluster := tok[1:]
			for pos := 0; pos < len(cluster); pos++ {
				ch := cluster[pos : pos+1]
				if ch == "h" || ch == "v" {
					sawMetaFastFlag = true
				}
				if exists, takesVal := lookupAnyCommandShorthand(root, ch); exists && takesVal {
					if pos+1 == len(cluster) {
						i++
					}
					break
				}
				if pos+1 < len(cluster) && cluster[pos+1] == '=' {
					break
				}
			}
			continue
		}
		if firstCmd == "" {
			firstCmd = tok
			if isLauncher(tok) {
				// Only meta flags appearing BEFORE the launcher verb are fast-path.
				return sawMetaFastFlag
			}
		}
	}
	if sawMetaFastFlag {
		return true
	}
	switch firstCmd {
	case "version", "completion", "completions", "help", "__complete", "__completeNoDesc":
		return true
	case "healthcheck":
		return sawPort || sawHealthFastFlag
	default:
		return false
	}
}
