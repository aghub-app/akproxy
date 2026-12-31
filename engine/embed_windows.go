//go:build bundledengine && amd64 && !server

package engine

import _ "embed"

//go:embed target/x86_64-pc-windows-msvc/release/akplugins.dll
var Image []byte
