#!/bin/sh

set -eu

# Use Homebrew Go if available, otherwise system go
GO_BIN="/opt/homebrew/bin/go"
if [ ! -f "$GO_BIN" ]; then
    GO_BIN="go"
fi

echo "Building Datatree..."
"$GO_BIN" build -o datatree .
cargo build --locked --release --manifest-path lance_helper/Cargo.toml --target-dir lance_helper/target

echo "Build complete."
