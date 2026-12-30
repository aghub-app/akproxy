package cli

import (
	"slices"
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
			sawMetaInCluster := false
			var nonMetaShorts []string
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
					sawMetaInCluster = true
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
					sawMetaInCluster = true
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
					if pos+1 < len(cluster) && cluster[pos+1] == '=' {
						nonMetaShorts = append(nonMetaShorts, "-"+cluster[pos:])
					} else if takesVal && pos+1 < len(cluster) {
						nonMetaShorts = append(nonMetaShorts, "-"+cluster[pos:])
					} else {
						nonMetaShorts = append(nonMetaShorts, "-"+ch)
					}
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
				if sawMetaInCluster && len(nonMetaShorts) > 0 {
					res.leadingFlags = append(res.leadingFlags, nonMetaShorts...)
				} else {
					res.leadingFlags = append(res.leadingFlags, tok)
				}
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

func findChildCommand(cmd *cobra.Command, token string) *cobra.Command {
	if cmd == nil || token == "" {
		return nil
	}
	for _, sub := range cmd.Commands() {
		if sub.Name() == token || slices.Contains(sub.Aliases, token) {
			return sub
		}
	}
	return nil
}

func lookupScopedFlag(root, cur *cobra.Command, name string) (exists bool, takesValue bool) {
	if cur != nil {
		if f := cur.Flags().Lookup(name); f != nil {
			return true, f.NoOptDefVal == ""
		}
		if f := cur.PersistentFlags().Lookup(name); f != nil {
			return true, f.NoOptDefVal == ""
		}
	}
	return lookupRootFlag(root, name)
}

func lookupScopedShorthand(root, cur *cobra.Command, short string) (exists bool, takesValue bool) {
	if cur != nil {
		if f := cur.Flags().ShorthandLookup(short); f != nil {
			return true, f.NoOptDefVal == ""
		}
		if f := cur.PersistentFlags().ShorthandLookup(short); f != nil {
			return true, f.NoOptDefVal == ""
		}
	}
	return lookupRootShorthand(root, short)
}

// findUnconsumedTestFlag detects Go -test.* / --test.* flags on non-launcher
// invocations before "--" so Cobra/pflag's testing-flag quirk can never silently
// ignore unknown -test.* tokens.
func findUnconsumedTestFlag(root *cobra.Command, args []string) string {
	cur := root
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
			if exists, takesVal := lookupScopedFlag(root, cur, name); exists && takesVal && !hasEq {
				i++
			}
			continue
		}
		if strings.HasPrefix(tok, "-") && len(tok) == 2 {
			if exists, takesVal := lookupScopedShorthand(root, cur, tok[1:]); exists && takesVal {
				i++
			}
			continue
		}
		if !strings.HasPrefix(tok, "-") || tok == "-" {
			if sub := findChildCommand(cur, tok); sub != nil {
				cur = sub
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

// scanPreParseHints inspects args with command-scoped flag arity before any
// pass-through launcher verb and before "--" so help rendering and early
// parse-error formatting respect --json, --lang, --config-dir, and --verbose
// without misinterpreting another flag's value as a root flag.
func scanPreParseHints(root *cobra.Command, args []string) preParseHints {
	var h preParseHints
	cur := root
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
			if sub := findChildCommand(cur, tok); sub != nil {
				cur = sub
			}
			continue
		}
		if strings.HasPrefix(tok, "--") && len(tok) > 2 {
			name, val, hasEq := strings.Cut(tok[2:], "=")
			rootExists, rootTakesVal := lookupRootFlag(root, name)
			if !rootExists {
				if scopedExists, scopedTakesVal := lookupScopedFlag(root, cur, name); scopedExists && scopedTakesVal && !hasEq {
					i++
				}
				continue
			}
			if rootTakesVal && !hasEq {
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
			continue
		}
		if strings.HasPrefix(tok, "-") && len(tok) > 1 {
			cluster := tok[1:]
			for pos := 0; pos < len(cluster); pos++ {
				ch := cluster[pos : pos+1]
				if exists, takesVal := lookupScopedShorthand(root, cur, ch); exists && takesVal {
					if pos+1 == len(cluster) {
						i++
					}
					break
				}
				if pos+1 < len(cluster) && cluster[pos+1] == '=' {
					break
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
// early flag-parse errors. Flag arity is strictly scoped to the active command.
func isFastPathInvocation(root *cobra.Command, args []string) bool {
	cur := root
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
			if exists, takesVal := lookupScopedFlag(root, cur, name); exists && takesVal && !hasEq {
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
				if exists, takesVal := lookupScopedShorthand(root, cur, ch); exists && takesVal {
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
		if sub := findChildCommand(cur, tok); sub != nil {
			cur = sub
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
