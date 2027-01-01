package desktop

import (
	"fmt"
	"math"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
	"gopkg.in/yaml.v3"
)

var upstreamKeys = map[string]string{"openai": "openai-compatibility", "claude": "claude-api-key", "gemini": "gemini-api-key"}

// Work on YAML nodes: a generic unmarshal can turn a key such as 00123
// into a number, and a Config round trip drops unknown user fields.
func yamlField(n *yaml.Node, key string) *yaml.Node {
	if n != nil && n.Kind == yaml.MappingNode {
		for i := 0; i < len(n.Content); i += 2 {
			if n.Content[i].Value == key {
				return n.Content[i+1]
			}
		}
	}
	return nil
}

func ensureField(root *yaml.Node, key string) *yaml.Node {
	if field := yamlField(root, key); field != nil {
		return field
	}
	field := new(yaml.Node)
	root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, field)
	return field
}

// Flatten only the three supported v8 groups in the private copy. Use the
// SDK's inheritance rules, including precedence over a legacy sibling.
func readUpstreams(base []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(base, &doc); err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, NewAppError(ErrCodeConfigRead, "配置无法读取: YAML 无效", "", nil)
	}
	root := doc.Content[0]
	groups := yamlField(root, "api-keys")
	if groups != nil && groups.Kind == yaml.MappingNode {
		for i := len(groups.Content) - 2; i >= 0; i -= 2 {
			name := groups.Content[i].Value
			key := name
			switch name {
			case "claude", "gemini":
				key = upstreamKeys[name]
			case "openai-compatibility":
			default:
				continue
			}
			flat, err := config.ExpandV8Groups(groups.Content[i+1], name)
			if err != nil {
				return nil, err
			}
			*ensureField(root, key) = *flat
			groups.Content = slices.Delete(groups.Content, i, i+2)
		}
	}
	return root, nil
}

func projectEffectiveConfig(baseYAML []byte, sources apiSourcesFile, authDir string, portOverride int) ([]byte, error) {
	return projectRuntimeConfig(baseYAML, sources, authDir, portOverride, 0)
}

func projectRuntimeConfig(baseYAML []byte, sources apiSourcesFile, authDir string, portOverride int, drainTimeout time.Duration) ([]byte, error) {
	root, err := readUpstreams(baseYAML)
	if err != nil {
		return nil, err
	}
	override := func(section, key string, value any) error {
		if nested := yamlField(yamlField(root, section), key); nested != nil {
			return nested.Encode(value)
		}
		return ensureField(root, key).Encode(value)
	}
	if err := override("oauth", "auth-dir", authDir); err != nil {
		return nil, err
	}
	if portOverride != 0 {
		if err := override("server", "port", portOverride); err != nil {
			return nil, err
		}
	}
	// Only serve enables SDK draining in the private projection. The SDK
	// accepts whole seconds, but Shutdown still observes the exact deadline.
	if drainTimeout > 0 {
		if err := override("server", "shutdown-timeout", int(math.Ceil(drainTimeout.Seconds()))); err != nil {
			return nil, err
		}
	}
	if len(sources.Legacy) > 0 {
		for family, key := range upstreamKeys {
			if list := yamlField(root, key); list != nil && list.Kind == yaml.SequenceNode {
				list.Content = slices.DeleteFunc(list.Content, func(n *yaml.Node) bool {
					_, fingerprint := legacyEndpoint(family, n)
					return fingerprint != "" && slices.Contains(sources.Legacy, fingerprint)
				})
			}
		}
	}
	for _, rec := range sources.Sources {
		for _, e := range rec.Endpoints {
			key := upstreamKeys[e.Family]
			if !e.valid() {
				return nil, NewAppError(ErrCodeConfigRead, "API 上游端点无效", "", nil)
			}
			item := providerEntry{Endpoint: e, APIKey: rec.APIKey}
			if e.Family == "openai" {
				item.APIKey = ""
				item.Keys = []providerKey{{rec.APIKey}}
			}
			var node yaml.Node
			if err := node.Encode(item); err != nil {
				return nil, err
			}
			list := ensureField(root, key)
			if list.Kind == 0 || list.Tag == "!!null" {
				*list = yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			}
			if list.Kind != yaml.SequenceNode {
				return nil, NewAppError(ErrCodeConfigRead, fmt.Sprintf("配置无法读取: %s 必须是列表", key), "", nil)
			}
			list.Content = append(list.Content, &node)
		}
	}
	if err := projectOutboundProxy(root); err != nil {
		return nil, err
	}
	return yaml.Marshal(root)
}

// CPA accepts a single global proxy. For endpoints with a known base URL,
// express exclusions and protocol-specific differences as credential overrides.
func projectOutboundProxy(root *yaml.Node) error {
	field := yamlField(yamlField(root, "requests"), "proxy-url")
	if field == nil {
		field = ensureField(root, "proxy-url")
	}
	var saved string
	if err := field.Decode(&saved); err != nil {
		return invalidProxyError()
	}
	cfg, err := outboundConfig(saved)
	if err != nil {
		return err
	}
	if err := field.Encode(cfg.HTTPSProxy); err != nil {
		return err
	}
	if cfg.HTTPSProxy == "" {
		return nil
	}
	forURL := cfg.ProxyFunc()
	for _, key := range []string{"openai-compatibility", "claude-api-key", "gemini-api-key", "codex-api-key", "xai-api-key", "vertex-api-key"} {
		list := yamlField(root, key)
		if list == nil || list.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range list.Content {
			if err := projectEndpointProxy(item, cfg.HTTPSProxy, forURL); err != nil {
				return err
			}
		}
	}
	return nil
}

func projectEndpointProxy(item *yaml.Node, global string, forURL func(*url.URL) (*url.URL, error)) error {
	base := yamlField(item, "base-url")
	if base == nil {
		return nil
	}
	target, err := url.Parse(strings.TrimSpace(base.Value))
	if err != nil || target.Host == "" {
		return nil
	}
	proxy, err := forURL(target)
	if err != nil {
		return err
	}
	override := "direct"
	if proxy != nil && !loopback(target) {
		override = proxy.String()
	}
	if override == global {
		return nil
	}
	entries := []*yaml.Node{item}
	if keys := yamlField(item, "api-key-entries"); keys != nil {
		entries = keys.Content
	}
	for _, entry := range entries {
		if entry.Kind != yaml.MappingNode {
			continue
		}
		value := ensureField(entry, "proxy-url")
		if strings.TrimSpace(value.Value) == "" {
			if err := value.Encode(override); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Runtime) project(file apiSourcesFile) ([]byte, *config.Config, error) {
	base, err := os.ReadFile(r.paths.Config)
	if err != nil {
		return nil, nil, err
	}
	port, _, err := EnvPort()
	if err != nil {
		return nil, nil, err
	}
	data, err := projectRuntimeConfig(base, file, r.paths.Auth, port, r.drainTimeout)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := config.ParseConfigBytes(data)
	if err != nil {
		return nil, nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	return data, cfg, CheckRunnable(cfg, r.paths.Auth)
}

func (r *Runtime) projectWithSourcesLocked() ([]byte, *config.Config, apiSourcesFile, bool, error) {
	file, upgraded, err := r.decodeSourcesLocked()
	if err != nil {
		return nil, nil, apiSourcesFile{}, false, err
	}
	data, cfg, err := r.project(file)
	if err != nil {
		return nil, nil, apiSourcesFile{}, false, err
	}
	return data, cfg, file, upgraded, nil
}

func (r *Runtime) projectLocked() ([]byte, *config.Config, error) {
	data, cfg, _, _, err := r.projectWithSourcesLocked()
	return data, cfg, err
}
