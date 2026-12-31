#!/bin/bash
# Only release builds use target-qualified outputs. Never pick up the dev
# library in engine/target/release or an old file beside the executable.
set -euo pipefail
cd "$(dirname "$0")/.."
build() {
  cargo +1.100.0 build --release --locked --manifest-path engine/Cargo.toml \
    --target-dir engine/target --target "$1"
}

case "$(go env GOOS)/$(go env GOARCH)" in
  darwin/arm64|darwin/amd64)
    export MACOSX_DEPLOYMENT_TARGET=12.0
    build aarch64-apple-darwin
    build x86_64-apple-darwin
    lib=engine/target/libakplugins.dylib
    lipo -create engine/target/{aarch64,x86_64}-apple-darwin/release/libakplugins.dylib -output "$lib"
    install_name_tool -id @rpath/libakplugins.dylib "$lib"
    codesign --force --sign - "$lib"
    ;;
  windows/amd64)
    export CARGO_TARGET_X86_64_PC_WINDOWS_MSVC_RUSTFLAGS="-C target-feature=+crt-static"
    build x86_64-pc-windows-msvc
    lib=engine/target/x86_64-pc-windows-msvc/release/akplugins.dll
    objdump -f "$lib" | grep 'file format pei-x86-64'
    imports=$(objdump -p "$lib" | grep 'DLL Name:')
    echo "$imports"
    if grep -Eiq 'VCRUNTIME|MSVCP[0-9]|libgcc|libstdc\+\+|libwinpthread' <<< "$imports"; then
      echo 'Unexpected redistributable runtime in akplugins.dll' >&2
      exit 1
    fi
    ;;
  linux/amd64)
    build x86_64-unknown-linux-gnu
    lib=engine/target/x86_64-unknown-linux-gnu/release/libakplugins.so
    LC_ALL=C readelf -h "$lib" | grep 'Machine:.*X86-64'
    deps=$(LC_ALL=C ldd "$lib")
    echo "$deps"
    if grep -q 'not found' <<< "$deps"; then exit 1; fi
    ;;
  *) echo 'Unsupported desktop release target' >&2; exit 1 ;;
esac
test -s "$lib"
