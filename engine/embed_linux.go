//go:build bundledengine && amd64 && !server

package engine

import _ "embed"

//go:embed target/x86_64-unknown-linux-gnu/release/libakplugins.so
var Image []byte
