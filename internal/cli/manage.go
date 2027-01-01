package cli

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
	"akproxy/internal/i18n"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

func arg(a []string) string {
	if len(a) > 0 {
		return a[0]
	}
	return ""
}

func (c *commandLine) status(path string, input any) error {
	var s control.Status
	if err := c.client.Call(c.ctx, path, input, &s); err != nil {
		return err
	}
	if s.ErrorDetail != nil {
		s.ErrorDetail = i18n.Error(s.ErrorDetail, c.english())
		s.Error = s.ErrorDetail.Message
	}
	if c.json {
		return c.print(s)
	}
	en := c.english()
	state := tr(en, "已停止", "stopped")
	if s.Running {
		state = tr(en, "运行中", "running")
	}
	lines := []string{s.AppName + " " + s.Version + " (" + s.Mode + ")", state + "  " + s.Address}
	if s.PublicURL != "" {
		lines = append(lines, tr(en, "公开地址", "Public URL")+"  "+s.PublicURL)
	}
	if s.RestartRequired {
		lines = append(lines, tr(en, "重启后生效", "Pending restart")+"  "+s.SavedAddress)
	}
	if s.Error != "" {
		lines = append(lines, s.Error)
	}
	return c.print(lines)
}

func (c *commandLine) management(root *cobra.Command) {
	root.AddCommand(command("status", "Show host and proxy status", cobra.NoArgs, func([]string) error { return c.status("status", nil) }))
	for _, name := range []string{"start", "stop", "restart", "port-fix"} {
		root.AddCommand(command(name, "Proxy lifecycle", cobra.NoArgs, func([]string) error {
			if name == "stop" {
				if err := c.confirm(name); err != nil {
					return err
				}
			}
			return c.status("service/"+name, struct{}{})
		}))
	}
	var path bool
	var lines int
	log := command("log", "Read host logs", cobra.NoArgs, func([]string) error {
		if path {
			var file string
			if err := c.client.Call(c.ctx, "log?path", nil, &file); err != nil {
				return err
			}
			if c.json {
				return c.print(file)
			}
			// Keep path whitespace intact while limiting terminal output to one line.
			breaks := strings.NewReplacer("\n", " ", "\u2028", " ", "\u2029", " ")
			_, err := fmt.Fprintln(c.out, breaks.Replace(termsafe.Text(file)))
			return err
		}
		if lines < 1 || lines > desktop.MaxLogTailLines {
			return usageError()
		}
		var tail []string
		if err := c.client.Call(c.ctx, fmt.Sprintf("log?lines=%d", lines), nil, &tail); err != nil {
			return err
		}
		return c.print(tail)
	})
	log.Aliases = []string{"logs"}
	log.Flags().IntVarP(&lines, "lines", "n", desktop.DefaultLogTailLines, "Number of lines")
	log.Flags().BoolVar(&path, "path", false, "Print the host log path")
	root.AddCommand(log, c.settings(), c.keys(), c.sources(), c.accounts(), c.login(false))
	root.AddCommand(command("usage [service]", "Query subscription usage", cobra.MaximumNArgs(1), func(a []string) error {
		var data control.Usage
		if err := c.client.Call(c.ctx, "usage", arg(a), &data); err != nil {
			return err
		}
		for i := range data.Entries {
			u := &data.Entries[i].Usage
			if u.ErrorDetail != nil {
				u.ErrorDetail = i18n.Error(u.ErrorDetail, c.english())
				u.Error = u.ErrorDetail.Message
			}
		}
		if c.json {
			return c.print(data.Entries)
		}
		if len(data.Entries) == 0 {
			return c.print(tr(c.english(), "还没有接入订阅账号", "No subscription accounts connected."))
		}
		p := desktop.DefaultAppPrefs()
		p.UsagePercentMode, p.UsageResetMode = data.PercentMode, data.ResetMode
		p.UsageShowExtra, p.UsageShowResets = data.ShowExtra, data.ShowResets
		return renderUsageEntries(c.out, data.Entries, p, time.Now(), c.english())
	}))
}

func (c *commandLine) settings() *cobra.Command {
	apply := func(path string, in any) error {
		var settings map[string]string
		if err := c.client.Call(c.ctx, path, in, &settings); err != nil {
			return err
		}
		return c.print(settings)
	}
	list := func([]string) error { return apply("settings", nil) }
	cmd := command("setting", "Manage service and application settings", cobra.NoArgs, list)
	cmd.Aliases = []string{"settings", "config"}
	cmd.AddCommand(command("list", "List all settings", cobra.NoArgs, list),
		command("validate", "Validate host configuration", cobra.NoArgs, func([]string) error { return c.request("settings/validate", nil) }),
		command("get <key>", "Print a setting", cobra.ExactArgs(1), func(a []string) error {
			var values map[string]string
			if err := c.client.Call(c.ctx, "settings", nil, &values); err != nil {
				return err
			}
			v, ok := values[a[0]]
			if !ok {
				return failure("INVALID_SETTING")
			}
			return c.print(v)
		}),
		command("reset <key>", "Restore a default", cobra.ExactArgs(1), func(a []string) error {
			return apply("settings/apply", control.Settings{Reset: a[0]})
		}),
		command("set <key=value>...", "Set one or more settings (also accepts KEY VALUE)", cobra.MinimumNArgs(1), func(a []string) error {
			if len(a) == 2 && !strings.Contains(a[0], "=") {
				a = []string{a[0] + "=" + a[1]}
			}
			values := map[string]string{}
			for _, kv := range a {
				k, v, ok := strings.Cut(kv, "=")
				if _, dup := values[k]; !ok || k == "" || dup {
					return usageError()
				}
				values[k] = v
			}
			return apply("settings/apply", control.Settings{Values: values})
		}))
	return cmd
}

func (c *commandLine) keys() *cobra.Command {
	var reveal, clear bool
	var label string
	var secret secretInput
	list := func([]string) error {
		var keys []desktop.ClientKey
		if err := c.client.Call(c.ctx, "keys/list", control.Key{Reveal: reveal}, &keys); err != nil {
			return err
		}
		if c.json {
			return c.print(keys)
		}
		w := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
		for _, key := range keys {
			value := key.Mask
			if reveal {
				value = key.Value
			}
			fmt.Fprintf(w, "%d\t%s\t%s\t%s\n", key.Index, termsafe.Line(key.ID), termsafe.Line(value), termsafe.Line(key.Label))
		}
		return w.Flush()
	}
	cmd := command("key", "Manage client keys", cobra.NoArgs, list)
	cmd.Aliases = []string{"keys"}
	ls := command("list", "List client keys", cobra.NoArgs, list)
	ls.Flags().BoolVar(&reveal, "reveal", false, "Include key values")
	add := command("add", "Add or generate a client key", cobra.NoArgs, func([]string) error {
		value, err := secret.read(c)
		if err != nil {
			return err
		}
		return c.request("keys/add", control.Key{Label: label, Value: value})
	})
	add.Flags().StringVar(&label, "label", "", "Key label")
	secret.flags(add, "value")
	rename := command("label <ref> [text]", "Change a key label", cobra.RangeArgs(1, 2), func(a []string) error {
		if len(a) == 2 {
			if clear || label != "" {
				return usageError()
			}
			label = a[1]
		}
		if (clear && label != "") || (!clear && strings.TrimSpace(label) == "") {
			return usageError()
		}
		return c.request("keys/label", control.Key{Ref: a[0], Label: label})
	})
	rename.Flags().StringVar(&label, "label", "", "New label")
	rename.Flags().BoolVar(&clear, "clear", false, "Clear label")
	cmd.AddCommand(ls, add, rename)
	for _, action := range []string{"rotate", "rm"} {
		cmd.AddCommand(command(action+" <ref>", "Use a unique SHA-256 prefix or label", cobra.ExactArgs(1), func(a []string) error {
			if err := c.confirm("key " + action + " " + a[0]); err != nil {
				return err
			}
			return c.request("keys/"+action, control.Key{Ref: a[0]})
		}))
	}
	return cmd
}

func (c *commandLine) sources() *cobra.Command {
	var source control.Source
	var secret secretInput
	list := func([]string) error { return c.request("sources", nil) }
	cmd := command("source", "Manage custom and template API sources", cobra.NoArgs, list)
	cmd.Aliases = []string{"sources"}
	templates := command("templates", "List provider templates", cobra.NoArgs, func([]string) error { return c.request("sources/templates", source) })
	templates.Flags().BoolVar(&source.Refresh, "refresh", false, "Refresh the provider catalog")
	add := command("add [template-id]", "Probe a URL or add a template", cobra.MaximumNArgs(1), func(a []string) error {
		if len(a) > 0 {
			if source.Template != "" {
				return usageError()
			}
			source.Template = a[0]
		}
		if (source.Template == "") == (source.BaseURL == "") {
			return usageError()
		}
		value, err := secret.read(c)
		if err != nil {
			return err
		}
		if value == "" {
			return failure(desktop.ErrCodeEmptyAPIKey)
		}
		source.APIKey = value
		return c.request("sources/add", source)
	})
	add.Flags().StringVar(&source.Template, "template", "", "Provider template ID")
	add.Flags().StringVar(&source.BaseURL, "base-url", "", "Upstream base URL")
	add.Flags().StringVar(&source.BaseURL, "url", "", "Upstream base URL")
	secret.flags(add, "api-key")
	cmd.AddCommand(command("list", "List API sources", cobra.NoArgs, list), templates, add)
	c.itemCommands(cmd)
	return cmd
}

func (c *commandLine) accounts() *cobra.Command {
	list := func(a []string) error { return c.request("accounts/list", arg(a)) }
	cmd := command("account [service]", "Manage subscription accounts", cobra.MaximumNArgs(1), list)
	cmd.Aliases = []string{"accounts"}
	cmd.AddCommand(command("list [service]", "List accounts", cobra.MaximumNArgs(1), list), c.login(false), c.login(true))
	c.itemCommands(cmd)
	return cmd
}

func (c *commandLine) itemCommands(parent *cobra.Command) {
	for _, action := range []string{"show", "refresh", "rm"} {
		parent.AddCommand(command(action+" <id>", action+" "+parent.Name(), cobra.ExactArgs(1), func(a []string) error {
			if action == "rm" {
				if err := c.confirm(parent.Name() + " rm " + a[0]); err != nil {
					return err
				}
			}
			path := parent.Name() + "s/" + action
			if parent.Name() == "source" {
				return c.request(path, control.Source{ID: a[0]})
			}
			return c.request(path, a[0])
		}))
	}
}
