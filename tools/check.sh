#!/usr/bin/env bash
# Check screen layouts with p2render and list only what is wrong.
#
#   tools/check.sh <name>=<config.json> ...
#
# Each layout is rendered with every sample data set in tools/ (typical, edge,
# worst, spare); the reports and images go to styles/previews/<name>/. Needs
# the firmware repo (for its fonts and icons): set P2_ROOT to a clone, or one
# is made in a temp folder.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(dirname "$here")"
if [ -z "${P2_ROOT:-}" ]; then
  P2_ROOT="$(mktemp -d)/repo"
  git clone --depth 1 --quiet https://github.com/photonicat/photonicat2_mini_display.git "$P2_ROOT"
fi

# Windows paths everywhere: Git Bash only converts a POSIX path when it is a
# whole argument, not inside the comma-separated list -data takes.
win() { case "$(uname -s)" in MINGW* | MSYS*) cygpath -w "$1" ;; *) printf '%s' "$1" ;; esac; }

exe="$here/p2render/p2render"
[ -x "$exe" ] || exe="$here/p2render/p2render.exe"
exe="$(win "$exe")"
assets="$(win "$P2_ROOT")"
sets=(typical edge worst spare)
samples=""
for s in "${sets[@]}"; do
  f="$(win "$here/sample-$s.json")"
  samples="${samples:+$samples,}$f"
done

mkdir -p "$root/styles/previews"
for item in "$@"; do
  name="${item%%=*}"
  cfg="$(win "${item#*=}")"
  out="$(win "$root/styles/previews/$name")"
  rm -rf "$root/styles/previews/$name"
  report="$root/styles/previews/$name.report.txt"
  "$exe" -root "$assets" -config "$cfg" -data "$samples" -out "$out" -scale 3 -columns 3 > "$report" 2>&1 || true
  echo "================ $name ================"
  grep -E '^(config|  (primary|accent|data))|TICKER|OVERLAP|CLIPPED|NOFONT|NOGLYPH|UNKNOWN|BADPOS|ICON' "$report" | cut -c1-190 || true
  grep -E '^→' "$report" | sed -E 's/; images in.*//' | tr '\n' ' ' || true
  echo
done
