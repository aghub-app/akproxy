package cli

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

var errNoModel = errors.New("no model selected")

func (c *commandLine) access(models, reveal bool) (control.Access, error) {
	var a control.Access
	endpoint := "connect"
	if models {
		endpoint = "models"
	}
	if err := c.client.Call(c.ctx, endpoint, control.Key{Ref: c.clientKey, Reveal: reveal}, &a); err != nil {
		return a, err
	}
	if c.server != "" {
		if a.PublicURL != "" {
			a.BaseURL = a.PublicURL
		} else if a.AllInterfaces {
			// The management hostname is the only remote address we know when the
			// deployment has not advertised an external proxy URL.
			server, _ := url.Parse(c.server)
			proxy, err := url.Parse(a.BaseURL)
			if err != nil || proxy.Port() == "" {
				return a, failure(desktop.ErrCodeInvalidBaseURL)
			}
			proxy.Host = net.JoinHostPort(server.Hostname(), proxy.Port())
			a.BaseURL = proxy.String()
		}
	}
	base, err := control.RemoteURL(a.BaseURL, c.server == "" || c.insecure)
	if err != nil {
		return a, err
	}
	a.BaseURL = base
	for _, id := range a.Models {
		if termsafe.Line(id) != id {
			return a, failure(desktop.ErrCodeModelsReadFailed)
		}
	}
	return a, nil
}

func (c *commandLine) accessCommands(root *cobra.Command) {
	var filter string
	models := command("models", "List live proxy models", cobra.NoArgs, func([]string) error {
		glob := strings.ContainsAny(filter, "*?[")
		pattern := strings.ToLower(strings.ReplaceAll(filter, "/", "\x00"))
		if _, err := path.Match(pattern, ""); glob && err != nil {
			return usageError()
		}
		data, err := c.access(true, false)
		if err != nil {
			return err
		}
		ids := []string{}
		for _, id := range data.Models {
			full := strings.ToLower(strings.ReplaceAll(id, "/", "\x00"))
			match := strings.Contains(full, pattern)
			if glob {
				match, _ = path.Match(pattern, full)
			}
			if match {
				ids = append(ids, id)
			}
		}
		return c.print(ids)
	})
	models.Flags().StringVar(&filter, "filter", "", "Substring or glob")
	root.AddCommand(models, c.model(), c.agent(), c.environment(), c.connection(), command("doctor", "Check configuration, proxy and local tools", cobra.NoArgs, c.doctor))
}

func (c *commandLine) modelPath() (string, error) {
	dir, err := c.localDir()
	return filepath.Join(dir, "cli.json"), err
}

func (c *commandLine) savedModel() (string, error) {
	file, err := c.modelPath()
	if err != nil {
		return "", err
	}
	id, err := ReadModelID(file)
	if errors.Is(err, errNoModel) {
		return "", nil
	}
	if err != nil {
		return "", failure(desktop.ErrCodeConfigRead)
	}
	return id, nil
}

func (c *commandLine) model() *cobra.Command {
	choose := func(a []string) error {
		if len(a) == 0 && !c.interactive() {
			return failure("CLI_TTY")
		}
		data, err := c.access(true, false)
		if err != nil {
			return err
		}
		if len(data.Models) == 0 {
			return failure(desktop.ErrCodeNoModelsDetected)
		}
		id := arg(a)
		if len(a) == 0 {
			current, err := c.savedModel()
			if err != nil {
				return err
			}
			id, err = pickWithGum(data.Models, current)
			if err != nil {
				return err
			}
		}
		if !slices.Contains(data.Models, id) {
			return failure("CLI_MODEL_UNKNOWN")
		}
		file, err := c.modelPath()
		if err != nil {
			return err
		}
		if os.MkdirAll(filepath.Dir(file), 0700) != nil || WriteModelID(file, id) != nil {
			return failure(desktop.ErrCodeConfigWrite)
		}
		return c.print(id)
	}
	cmd := command("model", "Choose the terminal default model", cobra.NoArgs, choose)
	var effective bool
	var agent string
	get := command("get", "Read the saved model", cobra.NoArgs, func([]string) error {
		id, err := c.savedModel()
		if err != nil {
			return err
		}
		if effective {
			if !slices.Contains(agents, agent) {
				return usageError()
			}
			data, err := c.access(true, false)
			if err != nil {
				return err
			}
			id = defaultModelFor(agent, id, data.Models)
			if id == "" {
				return failure(desktop.ErrCodeNoModelsDetected)
			}
		}
		return c.print(id)
	})
	get.Flags().BoolVar(&effective, "effective", false, "Show the effective default")
	get.Flags().StringVar(&agent, "agent", "claude", "Tool preference for --effective")
	cmd.AddCommand(get, command("set <id>", "Save a live model", cobra.ExactArgs(1), choose),
		command("clear", "Remove the terminal default", cobra.NoArgs, func([]string) error {
			file, err := c.modelPath()
			if err != nil {
				return err
			}
			if err = os.Remove(file); err != nil && !os.IsNotExist(err) {
				return failure(desktop.ErrCodeConfigWrite)
			}
			return c.print(true)
		}))
	return cmd
}

func (c *commandLine) launch(name string, args []string) error {
	data, err := c.access(true, true)
	if err != nil {
		return err
	}
	if len(data.Models) == 0 {
		return failure(desktop.ErrCodeNoModelsDetected)
	}
	saved, err := c.savedModel()
	if err != nil {
		return err
	}
	model := defaultModelFor(name, saved, data.Models)
	launch, err := BuildLaunch(name, data.BaseURL, data.ClientKey, model, data.Models, args)
	if err != nil {
		return failure("CLI_AGENT_FAILED")
	}
	launch.Clear = append(launch.Clear, c.tokenEnv)
	if err = start(launch); err != nil {
		var exitErr *exec.ExitError
		var app *desktop.AppError
		if errors.As(err, &exitErr) || errors.As(err, &app) {
			return err
		}
		return failure("CLI_AGENT_FAILED")
	}
	return nil
}

func (c *commandLine) localAgents() map[string]string {
	paths := map[string]string{}
	for _, name := range agents {
		if file, ok := desktop.FindBinaryExcludingEnv(name, c.tokenEnv); ok {
			paths[name] = file
		}
	}
	return paths
}

func (c *commandLine) agent() *cobra.Command {
	var reveal bool
	var model string
	list := func([]string) error { return c.print(c.localAgents()) }
	cmd := command("agent", "Detect local coding agents", cobra.NoArgs, list)
	cmd.Aliases = []string{"agents"}
	inspect := command("inspect <agent>", "Preview a local launch", cobra.ExactArgs(1), func(a []string) error {
		if !slices.Contains(agents, a[0]) {
			return usageError()
		}
		data, err := c.access(true, reveal)
		if err != nil {
			return err
		}
		if model == "" {
			saved, err := c.savedModel()
			if err != nil {
				return err
			}
			model = defaultModelFor(a[0], saved, data.Models)
		}
		exe, _ := desktop.FindBinaryExcludingEnv(a[0], c.tokenEnv)
		return c.print(map[string]any{"agent": a[0], "path": exe, "model": model, "connection": data})
	})
	inspect.Flags().BoolVar(&reveal, "reveal", false, "Include the client key")
	inspect.Flags().StringVar(&model, "model", "", "Preview an explicit model")
	cmd.AddCommand(command("list", "List installed agents", cobra.NoArgs, list), inspect)
	return cmd
}

func (c *commandLine) doctor([]string) error {
	if err := c.client.Call(c.ctx, "settings/validate", nil, nil); err != nil {
		return err
	}
	data, err := c.access(true, false)
	if err != nil {
		return err
	}
	if len(data.Models) == 0 {
		return failure(desktop.ErrCodeNoModelsDetected)
	}
	return c.print(map[string]any{"settings": "ok", "baseUrl": data.BaseURL, "models": len(data.Models), "agents": desktop.DetectInstalledAgentsExcludingEnv(c.tokenEnv)})
}

func (c *commandLine) connection() *cobra.Command {
	var reveal, curl bool
	cmd := command("connect", "Show connection information", cobra.NoArgs, func([]string) error {
		data, err := c.access(false, reveal)
		if err != nil {
			return err
		}
		info := map[string]string{"baseUrl": data.BaseURL + "/v1", "docs": data.BaseURL + "/docs"}
		if reveal {
			info["clientKey"] = data.ClientKey
		}
		if curl {
			info["curl"] = "curl " + shellQuote("sh", data.BaseURL+"/v1/models") + ` -H "Authorization: Bearer $OPENAI_API_KEY"`
		}
		return c.print(info)
	})
	cmd.Flags().BoolVar(&reveal, "reveal", false, "Include the client key")
	cmd.Flags().BoolVar(&curl, "curl", false, "Include a curl example")
	return cmd
}

func shellQuote(shell, v string) string {
	switch shell {
	case "pwsh":
		return "'" + strings.ReplaceAll(v, "'", "''") + "'"
	case "fish":
		return "'" + strings.NewReplacer("\\", "\\\\", "'", "\\'").Replace(v) + "'"
	case "dotenv":
		return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "$", "\\$", "`", "\\`").Replace(v) + "\""
	default:
		return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
	}
}

func (c *commandLine) environment() *cobra.Command {
	var reveal bool
	var shell, format string
	cmd := command("env", "Export proxy environment variables", cobra.NoArgs, func([]string) error {
		if !slices.Contains([]string{"sh", "pwsh", "fish", "dotenv"}, shell) || !slices.Contains([]string{"all", "openai", "anthropic"}, format) {
			return usageError()
		}
		data, err := c.access(false, reveal)
		if err != nil {
			return err
		}
		vars := map[string]string{}
		if format != "anthropic" {
			vars["OPENAI_BASE_URL"] = data.BaseURL + "/v1"
			if reveal {
				vars["OPENAI_API_KEY"] = data.ClientKey
			}
		}
		if format != "openai" {
			vars["ANTHROPIC_BASE_URL"] = data.BaseURL
			if reveal {
				vars["ANTHROPIC_API_KEY"] = data.ClientKey
			}
		}
		if c.json {
			return c.print(vars)
		}
		for _, name := range []string{"OPENAI_BASE_URL", "OPENAI_API_KEY", "ANTHROPIC_BASE_URL", "ANTHROPIC_API_KEY"} {
			v, ok := vars[name]
			if !ok {
				continue
			}
			if termsafe.Line(v) != v {
				return failure(desktop.ErrCodeConfigRead)
			}
			pattern := map[string]string{"sh": "export %s=%s\n", "fish": "set -gx %s %s\n", "pwsh": "$env:%s=%s\n", "dotenv": "%s=%s\n"}[shell]
			if _, err = fmt.Fprintf(c.out, pattern, name, shellQuote(shell, v)); err != nil {
				return err
			}
		}
		return nil
	})
	cmd.Flags().BoolVar(&reveal, "reveal", false, "Include secret variables")
	cmd.Flags().StringVar(&shell, "shell", "sh", "sh, fish, pwsh or dotenv")
	cmd.Flags().StringVar(&format, "format", "all", "all, openai or anthropic")
	return cmd
}
