package plugins

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/evanw/esbuild/pkg/api"
)

type Metadata struct {
	Package     string            `json:"package"`
	Name        string            `json:"name"`
	Kind        string            `json:"kind"`
	Version     string            `json:"version"`
	Description string            `json:"description"`
	Summary     map[string]string `json:"summary"`
	Icon        string            `json:"icon"`
	Author      string            `json:"author"`
	Providers   []string          `json:"providers"`
	Example     json.RawMessage   `json:"example"`
	Community   bool              `json:"community"`
}

func (m Metadata) Text(lang string) string {
	base, _, _ := strings.Cut(lang, "-")
	return first(m.Summary[lang], m.Summary[base], m.Summary["en"], m.Description)
}
func first(fields ...string) string {
	for _, s := range fields {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}
func clean(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n || strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return ""
	}
	return s
}
func icon(s string) string {
	if len(s) <= 3<<19 && (strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "data:image/") || token.MatchString(s)) {
		return s
	}
	return ""
}

var token = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,150}$`)
var packageID = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$`)

type manifest struct {
	Name, Version, Description, Main string
	Author, Exports                  any
	Publisher                        struct{ Name string } `json:"_npmUser"`
	Magpie                           struct {
		Name, Icon, Gateway, Middleware string
		Summary                         map[string]any
		Options                         json.RawMessage
		Providers, Page                 any
	}
	Dist struct{ Tarball, Integrity string }
}

// A middleware package can ship a local page server as its only main.
// Page services are outside the approved plugin categories.
func (p manifest) hasCompanion() bool {
	if p.Main == "" && p.Exports == nil {
		return false
	}
	page, _ := p.Magpie.Page.(map[string]any)
	exports, _ := p.Exports.(map[string]any)
	return page["service"] == nil || exports["./server"] != nil || p.Magpie.Providers != nil
}

func (p manifest) meta(list Metadata) Metadata {
	m := p.Magpie
	author, _ := p.Author.(string)
	if a, ok := p.Author.(map[string]any); ok {
		author, _ = a["name"].(string)
	}
	sums := map[string]string{}
	for k, v := range m.Summary {
		if s, _ := v.(string); clean(k, 12) != "" && clean(s, 1200) != "" {
			sums[k] = clean(s, 1200)
		}
	}
	for k, v := range list.Summary {
		if clean(k, 12) != "" && clean(v, 1200) != "" {
			sums[k] = clean(v, 1200)
		}
	}
	kind := "provider"
	if first(m.Middleware, m.Gateway) != "" {
		kind = "middleware"
		if p.hasCompanion() {
			kind = "dual"
		}
	}
	ids := list.Providers
	if len(ids) == 0 {
		switch list := m.Providers.(type) {
		case []any:
			for _, v := range list {
				if id, ok := v.(string); ok {
					ids = append(ids, id)
				}
			}
		case map[string]any:
			for k := range list {
				ids = append(ids, k)
			}
			slices.Sort(ids)
		}
	}
	return Metadata{Package: p.Name, Name: first(clean(list.Name, 120), clean(m.Name, 120), p.Name), Kind: kind, Version: p.Version, Description: p.Description, Summary: sums, Icon: first(icon(list.Icon), icon(m.Icon)), Author: first(clean(author, 180), clean(p.Publisher.Name, 180)), Providers: ids, Example: m.Options, Community: list.Community}
}
func pick(x any) string {
	if s, ok := x.(string); ok {
		return s
	}
	if obj, ok := x.(map[string]any); ok {
		return first(pick(obj["import"]), pick(obj["default"]))
	}
	return ""
}
func (p manifest) entries() []string {
	obj, _ := p.Exports.(map[string]any)
	return []string{pick(obj["./server"]), p.Main, pick(obj["."]), pick(p.Exports), "index.js", "index.mjs", "index.ts", "index.cjs"}
}

const maxPackage = 16 << 20

type files map[string]string

func safe(name string) bool {
	return fs.ValidPath(name) && name != "." && !strings.ContainsAny(name, ":\\\x00")
}
func (f files) add(name string, r io.Reader, left *int64) error {
	if !safe(name) || len(f) >= 1024 {
		return Invalid
	}
	if _, ok := f[name]; ok {
		return Invalid
	}
	b, err := io.ReadAll(io.LimitReader(r, *left+1))
	*left -= int64(len(b))
	if err != nil || *left < 0 {
		return Invalid
	}
	switch path.Ext(name) {
	case ".png", ".webp":
		f[name] = base64.StdEncoding.EncodeToString(b)
	case ".js", ".mjs", ".cjs", ".ts", ".json":
		f[name] = string(b)
	}
	return nil
}
func local(dir string) (files, error) {
	st, err := os.Lstat(dir)
	if err != nil {
		return nil, Invalid
	}
	f := files{}
	left := int64(maxPackage)
	if !st.IsDir() {
		name := filepath.Base(dir)
		if !st.Mode().IsRegular() {
			return nil, Invalid
		}
		kind := "main"
		for _, suffix := range []string{".middleware.js", ".middleware.mjs", ".gateway.js", ".gateway.mjs"} {
			if strings.HasSuffix(name, suffix) {
				kind = "gateway"
			}
		}
		pkg := manifest{Name: name, Main: name}
		if kind == "gateway" {
			pkg.Main = ""
			pkg.Magpie.Middleware = name
		}
		b, _ := json.Marshal(pkg)
		f["package.json"] = string(b)
		file, err := os.Open(dir)
		if err != nil {
			return nil, Invalid
		}
		defer file.Close()
		return f, f.add(name, file, &left)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, Invalid
	}
	defer root.Close()
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return Invalid
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return Invalid
		}
		file, err := root.Open(name)
		if err != nil {
			return Invalid
		}
		defer file.Close()
		return f.add(name, file, &left)
	})
	if err != nil {
		return nil, Invalid
	}
	return f, nil
}
func unpack(data []byte) (files, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, Invalid
	}
	defer gz.Close()
	tr := tar.NewReader(io.LimitReader(gz, maxPackage+2<<20))
	f := files{}
	left := int64(maxPackage)
	for i := 0; i < 2048; i++ {
		h, err := tr.Next()
		if err == io.EOF {
			return f, nil
		}
		if err != nil || !strings.HasPrefix(h.Name, "package/") {
			return nil, Invalid
		}
		name := strings.TrimPrefix(h.Name, "package/")
		if h.Typeflag == tar.TypeDir && (name == "" || safe(strings.TrimSuffix(name, "/"))) {
			continue
		}
		if h.Typeflag != tar.TypeReg || f.add(name, tr, &left) != nil {
			return nil, Invalid
		}
	}
	return nil, Invalid
}
func (f files) manifest() (manifest, error) {
	var p manifest
	if json.Unmarshal([]byte(f["package.json"]), &p) != nil || !packageID.MatchString(p.Name) || len(p.Name) > 214 {
		return p, Invalid
	}
	return p, nil
}

// esbuild only sees a virtual package. Never invoke the default disk resolver,
// even for absolute paths, computed imports, package exports or source maps.
func (f files) bundle(entry string) (string, error) {
	name := strings.TrimPrefix(strings.TrimSpace(entry), "./")
	if !safe(name) || f[name] == "" {
		return "", Invalid
	}
	quoted, _ := json.Marshal("./" + name)
	src := "import * as mod from " + string(quoted) + "; globalThis.__package = mod"
	loader := api.Plugin{Name: "snapshot", Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: ".*"}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
			if strings.HasPrefix(a.Path, "node:") || strings.HasPrefix(a.Path, "bun:") || a.Kind == api.ResolveJSDynamicImport && !strings.HasPrefix(a.Path, ".") {
				return api.OnResolveResult{Path: a.Path, Namespace: "denied"}, nil
			}
			if !strings.HasPrefix(a.Path, "./") && !strings.HasPrefix(a.Path, "../") {
				return api.OnResolveResult{}, Denied
			}
			key := path.Join(path.Dir(a.Importer), a.Path)
			if !safe(key) {
				return api.OnResolveResult{}, Denied
			}
			for _, suffix := range []string{"", ".js", ".mjs", ".ts", ".json", "/index.js"} {
				if _, ok := f[key+suffix]; ok {
					return api.OnResolveResult{Path: key + suffix, Namespace: "snapshot"}, nil
				}
			}
			return api.OnResolveResult{}, Invalid
		})
		b.OnLoad(api.OnLoadOptions{Filter: ".*", Namespace: "denied"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
			// Some providers import desktop login helpers during initialisation.
			// Their file/process/socket operations must fail even if the import succeeds.
			s := "module.exports=new Proxy({},{get(){return ()=>{throw Error('unsupported')}}})"
			if !strings.HasPrefix(a.Path, "node:") {
				s = "throw Error('denied')"
			}
			switch a.Path {
			case "node:buffer":
				s = "module.exports={Buffer}"
			case "node:process":
				s = "module.exports=__process"
			case "node:path", "node:path/posix":
				s = `const join=(...parts)=>parts.join("/").replace(/[/]+/g,"/");module.exports={join,resolve:join,dirname:p=>p.split("/").slice(0,-1).join("/"),basename:p=>p.split("/").pop(),sep:"/"};module.exports.posix=module.exports;module.exports.win32=module.exports`
			case "node:os":
				s = `module.exports={homedir:()=>"/virtual/home",tmpdir:()=>"/virtual/tmp",platform:()=>"unsupported",arch:()=>"unknown",networkInterfaces:()=>({}),hostname:()=>"virtual",release:()=>"unknown"}`
			case "node:url":
				s = `module.exports={URL,URLSearchParams,fileURLToPath:v=>new URL(v).pathname,pathToFileURL:p=>new URL("file://"+p)}`
			case "node:module":
				s = `module.exports={createRequire:()=>()=>{throw Error("denied")}}`
			case "node:async_hooks":
				s = `module.exports=globalThis.__async_hooks_module`
			case "node:util":
				s = `module.exports=globalThis.__util_module`
			case "node:child_process":
				s = `module.exports={execFile(){throw Error("denied")},exec(){throw Error("denied")}}`
			case "node:fs", "node:fs/promises":
				assets := map[string]string{}
				for name, content := range f {
					switch path.Ext(name) {
					case ".json":
						assets["/package/"+name] = base64.StdEncoding.EncodeToString([]byte(content))
					case ".png", ".webp":
						assets["/package/"+name] = content
					}
				}
				s = `const assets=` + encode(assets) + `;
 const key=x=>x instanceof URL ? x.pathname:String(x);
 function readFileSync(p,enc){
 const k=key(p); if(!Object.hasOwn(assets,k))throw Error("denied")
 const b=Buffer.from(assets[k],"base64");return enc?b.toString(enc):b
 }
 const promises={readFile:async(...args)=>readFileSync(...args)};
 module.exports={existsSync:x=>Object.hasOwn(assets,key(x)),readFileSync,promises,...promises}`
			case "node:crypto":
				s = `module.exports=globalThis.__crypto_module`
			}
			return api.OnLoadResult{Contents: &s, Loader: api.LoaderJS}, nil
		})
		b.OnLoad(api.OnLoadOptions{Filter: ".*", Namespace: "snapshot"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
			s := f[a.Path]
			loader := api.LoaderJS
			if strings.HasSuffix(a.Path, ".ts") {
				loader = api.LoaderTS
			} else if strings.HasSuffix(a.Path, ".json") {
				loader = api.LoaderJSON
			}
			return api.OnLoadResult{Contents: &s, Loader: loader}, nil
		})
	}}
	r := api.Build(api.BuildOptions{Define: map[string]string{"import.meta.url": `"file:///package/index.mjs"`, "import.meta.main": "false", "import.meta.dirname": `"/package"`, "process": "__process"}, Stdin: &api.StdinOptions{Contents: src, Sourcefile: "entry.js"}, Bundle: true, Plugins: []api.Plugin{loader}, Format: api.FormatESModule, Platform: api.PlatformNeutral, LogLevel: api.LogLevelSilent, LegalComments: api.LegalCommentsInline})
	if len(r.Errors) > 0 || len(r.OutputFiles) != 1 || len(r.OutputFiles[0].Contents) > maxPackage {
		return "", Invalid
	}
	return string(r.OutputFiles[0].Contents), nil
}
