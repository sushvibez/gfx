#!/usr/bin/env bash
# Build an example for the browser into examples/<name>/web/.
# Usage: scripts/build-web.sh [example]   (default: triangle)
# Serve that directory (e.g. `python3 -m http.server`) and open index.html.
#
# Files: the page loads scripts/web/gfxfs.js, which serves the program's file
# reads (os.Open, os.ReadFile, os.Stat, os.ReadDir) over HTTP from web/fs/.
# The program's working directory is "/", so "../build/x" and "build/x" both
# read web/fs/build/x. GFX_WEB_FS names directories (relative to the repo
# root) to serve that way; they are symlinked, not copied, and listed in
# web/fs/manifest.json so Stat and ReadDir work on them:
#   GFX_WEB_FS="build/assets build/textures build/models" scripts/build-web.sh fps
set -euo pipefail

NAME="${1:-triangle}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WEB="$ROOT/examples/$NAME/web"

[ -d "$ROOT/examples/$NAME" ] || { echo "unknown example: $NAME" >&2; exit 1; }
mkdir -p "$WEB"
# A page to load it, unless the example ships its own: the same page every
# example uses, titled after it.
if [ ! -f "$WEB/index.html" ]; then
  sed "s|<title>graphics: counter</title>|<title>graphics: $NAME</title>|" \
    "$ROOT/examples/counter/web/index.html" > "$WEB/index.html"
fi
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" "$WEB/wasm_exec.js"
cp "$ROOT/scripts/web/gfxfs.js" "$WEB/gfxfs.js"

if [ -n "${GFX_WEB_FS:-}" ]; then
  rm -rf "$WEB/fs"
  for dir in $GFX_WEB_FS; do
    [ -d "$ROOT/$dir" ] || { echo "GFX_WEB_FS: no directory $ROOT/$dir" >&2; exit 1; }
    mkdir -p "$WEB/fs/$(dirname "$dir")"
    ln -s "$ROOT/$dir" "$WEB/fs/$dir"
  done
  # manifest.json: {"files": {"/<path>": <size>, ...}}
  (cd "$WEB/fs" && find -L . -type f ! -name manifest.json -printf '%s %P\n' | sort -k2 |
    awk 'BEGIN { printf "{\"files\": {" }
         { size = $1; sub(/^[0-9]+ /, ""); gsub(/\\/, "\\\\"); gsub(/"/, "\\\"");
           printf "%s\n  \"/%s\": %s", (NR > 1 ? "," : ""), $0, size }
         END { print "\n}}" }' > manifest.json)
  echo "fs: $(grep -c '": ' "$WEB/fs/manifest.json") files from $GFX_WEB_FS"
fi

(cd "$ROOT/examples" && GOOS=js GOARCH=wasm go build -ldflags="-s -w" -o "$WEB/main.wasm" "./$NAME")
ls -lh "$WEB"
