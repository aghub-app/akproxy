package cli

import (
	"context"
	"fmt"
	"net/http"

	"akproxy/internal/control"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

type PluginInfoDTO struct {
	Package string `json:"package"`
	Version string `json:"version"`
	Enabled bool   `json:"enabled"`
	Loaded  bool   `json:"loaded"`
}

type PluginListDTO struct {
	SchemaVersion int             `json:"schemaVersion"`
	Plugins       []PluginInfoDTO `json:"plugins"`
}

func (b *localOfflineBackend) ListPlugins(context.Context) ([]PluginInfoDTO, error) {
	return nil, b.noLiveHostError()
}

func (b *localIPCBackend) ListPlugins(ctx context.Context) ([]PluginInfoDTO, error) {
	var items []PluginInfoDTO
	if err := b.client.DoJSON(ctx, http.MethodGet, control.PathPlugins, nil, &items); err != nil {
		return nil, mapControlError(ctx, err, OutcomeUnchanged)
	}
	return items, nil
}

func pluginCommand(ctx *cliContext, lang Lang) *cobra.Command {
	short := tr(lang, "列出运行中本机代理的已安装插件和加载状态", "List installed plugins and load status from the running local proxy")
	run := func(cmd *cobra.Command, _ []string) error {
		backend, err := ctx.resolveBackend(cmd.Context(), true)
		if err != nil {
			return err
		}
		items, err := backend.ListPlugins(cmd.Context())
		if err != nil {
			return err
		}
		if ctx.flags.jsonOut {
			return wrapWithOutcome(writeJSONOut(ctx.stdout, PluginListDTO{SchemaVersion: cliSchemaVersion, Plugins: items}), OutcomeUnchanged)
		}
		if len(items) == 0 {
			_, err := fmt.Fprintln(ctx.stdout, tr(lang, "尚未安装插件", "No plugins installed"))
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
		for _, p := range items {
			state := tr(lang, "已停用", "disabled")
			if p.Loaded {
				state = tr(lang, "已加载", "loaded")
			} else if p.Enabled {
				state = tr(lang, "已启用但未加载", "enabled but not loaded")
			}
			if _, err := fmt.Fprintf(ctx.stdout, "%s  %s  %s\n", termsafe.Line(p.Package), termsafe.Line(p.Version), state); err != nil {
				return wrapWithOutcome(err, OutcomeUnchanged)
			}
		}
		return nil
	}
	cmd := &cobra.Command{Use: "plugin", Aliases: []string{"plugins"}, Short: short, Args: noArgs, RunE: run}
	cmd.AddCommand(&cobra.Command{Use: "list", Short: short, Args: noArgs, RunE: run})
	return cmd
}
