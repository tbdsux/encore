#!/bin/sh
# Installs the ksong toolkit (songs, stems and word sync for .ksong bundles) into its own
# environment and links it into ~/.local/bin: `bun run ksong:install`, or `bun run ksong:install <dir>`.
set -eu

dir=${1:-${XDG_DATA_HOME:-$HOME/.local/share}/ksong}

if ! command -v uv >/dev/null 2>&1; then
  echo "Installing ksong needs uv: brew install uv, or see https://docs.astral.sh/uv/." >&2
  exit 1
fi

repo=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$dir"
dir=$(cd "$dir" && pwd) # uv and the link below must agree on a relative <dir>
# uv rebuilds a non-editable project only when pyproject.toml changes: reinstall ksong itself
# so edits to its code reach the installed copy.
UV_PROJECT_ENVIRONMENT="$dir" uv sync --locked --no-dev --extra separator --no-editable \
  --reinstall-package ksong --project "$repo/tools/ksong"
mkdir -p "$HOME/.local/bin"
ln -sf "$dir/bin/ksong" "$HOME/.local/bin/ksong"
"$dir/bin/ksong" check --download
echo "Installed ksong in $dir, linked as ~/.local/bin/ksong."
case ":$PATH:" in
  *":$HOME/.local/bin:"*) ;;
  *) echo "Add ~/.local/bin to your PATH to run it as ksong." ;;
esac

# ksong replaces the ai-separator CLI, and Encore no longer runs the AI worker it used to install.
# This never deletes either.
old="${XDG_DATA_HOME:-$HOME/.local/share}/ai-separator"
if [ -d "$old" ] && [ "$old" != "$dir" ]; then
  echo "ksong replaces the ai-separator CLI installed in $old: you can delete that folder."
fi
if [ -L "$HOME/.local/bin/ai-separator" ] || [ -e "$HOME/.local/bin/ai-separator" ]; then
  echo "ksong replaces ~/.local/bin/ai-separator (ai-separator PATH... is now ksong separate PATH...): you can delete that link."
fi
case $(uname -s) in
  Darwin) worker="$HOME/Library/Application Support/Encore/ai-worker" ;;
  *) worker="${XDG_CONFIG_HOME:-$HOME/.config}/Encore/ai-worker" ;;
esac
if [ -d "$worker" ]; then
  echo "Encore no longer uses the AI worker in $worker: you can delete that folder."
fi
