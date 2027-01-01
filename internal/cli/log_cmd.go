package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"

	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

func logCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return newLogCmd(
		ctx,
		lang,
		"log",
		tr(lang, "纯本机离线查看运行日志路径或最近日志内容", "Show local runtime log path or recent sanitized log lines offline"),
	)
}

func logsCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return newLogCmd(
		ctx,
		lang,
		"logs",
		tr(lang, "查看运行日志（等同于 log）", "Show local runtime logs (shortcut for log)"),
	)
}

func newLogCmd(ctx *cliContext, lang Lang, use, short string) *cobra.Command {
	var pathOnly bool
	var lines int
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runLog(cmd.Context(), ctx, pathOnly, lines, cmd.Flags().Changed("lines"))
		},
	}
	cmd.Flags().BoolVar(&pathOnly, "path", false, tr(lang, "仅输出日志文件的本机路径", "Print only the local log file path"))
	cmd.Flags().IntVarP(&lines, "lines", "n", desktop.DefaultLogTailLines, tr(lang,
		fmt.Sprintf("输出末尾日志行数 (1-%d)", desktop.MaxLogTailLines),
		fmt.Sprintf("Number of trailing log lines to print (1-%d)", desktop.MaxLogTailLines),
	))
	return cmd
}

func runLog(reqCtx context.Context, ctx *cliContext, pathOnly bool, lines int, linesChanged bool) error {
	if reqCtx != nil && reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}

	// Validate flags strictly before touching disk.
	if pathOnly && linesChanged {
		return usageError("conflicting_flags", map[string]string{
			"flag":  "--path",
			"other": "--lines",
		}, nil)
	}
	if !pathOnly && (lines <= 0 || lines > desktop.MaxLogTailLines) {
		return usageError("invalid_lines", map[string]string{
			"value": strconv.Itoa(lines),
			"max":   strconv.Itoa(desktop.MaxLogTailLines),
		}, nil)
	}

	// Purely local & network-offline, zero disk writes.
	paths, err := ctx.paths()
	if err != nil {
		return err
	}
	logPath := desktop.LogPath(paths)
	exists := false
	if info, statErr := os.Stat(logPath); statErr == nil {
		if info.IsDir() {
			return wrapWithOutcome(
				desktop.NewAppError(desktop.ErrCodeConfigRead, "", "", map[string]string{"resource": "log"}),
				OutcomeUnchanged,
			)
		}
		exists = true
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", map[string]string{"resource": "log"}, statErr),
			OutcomeUnchanged,
		)
	}

	if pathOnly {
		if ctx.flags.jsonOut {
			return wrapWithOutcome(writeJSONOut(ctx.stdout, LogDTO{
				SchemaVersion: cliSchemaVersion,
				Path:          logPath,
				Exists:        exists,
				PathOnly:      true,
			}), OutcomeUnchanged)
		}
		_, writeErr := fmt.Fprintln(ctx.stdout, logPath)
		return wrapWithOutcome(writeErr, OutcomeUnchanged)
	}

	tail, err := desktop.ReadLogTail(logPath, lines)
	if err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if tail == nil {
		tail = []string{}
	}

	if ctx.flags.jsonOut {
		return wrapWithOutcome(writeJSONOut(ctx.stdout, LogDTO{
			SchemaVersion:  cliSchemaVersion,
			Path:           logPath,
			Exists:         exists,
			LinesRequested: lines,
			Count:          len(tail),
			Lines:          tail,
		}), OutcomeUnchanged)
	}

	if !exists {
		lang := ctx.lang(false, "", false, "")
		_, _ = fmt.Fprintln(ctx.stderr, tr(lang,
			fmt.Sprintf("日志文件尚未创建：%s", termsafe.Line(logPath)),
			fmt.Sprintf("Log file does not exist yet: %s", termsafe.Line(logPath)),
		))
		return nil
	}
	for _, line := range tail {
		if _, err := fmt.Fprintln(ctx.stdout, termsafe.Line(line)); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	return nil
}
