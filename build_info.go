package main

import (
	"embed"
	"runtime"

	"akproxy/internal/desktop"
)

//go:embed all:frontend/dist
var assets embed.FS

// Release builds inject the tag. Development builds never replace themselves.
var version = "dev"

// Development build metadata is injected by the build task.
var buildRevision string

type BuildInfo struct {
	Mode     string `json:"mode"`
	Version  string `json:"version"`
	Revision string `json:"revision"`
}

func prefsRoot() string {
	paths, err := desktop.Resolve()
	if err != nil {
		return ""
	}
	return paths.Root
}

func platformLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS " + runtime.GOARCH
	case "windows":
		return "Windows " + runtime.GOARCH
	case "linux":
		return "Linux " + runtime.GOARCH
	default:
		return runtime.GOOS + " " + runtime.GOARCH
	}
}

func (a *App) BuildInfo() BuildInfo {
	info := BuildInfo{Version: version, Mode: buildMode}
	if version == "dev" {
		info.Revision = buildRevision
	}
	return info
}
