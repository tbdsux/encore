#!/bin/sh
# Installs the ai-separator CLI (stems and word sync for .ksong bundles) into its own environment
# and links it into ~/.local/bin: `bun run separator:install`, or `bun run separator:install <dir>`.
set -eu

dir=${1:-${XDG_DATA_HOME:-$HOME/.local/share}/ai-separator}

if ! command -v uv >/dev/null 2>&1; then
  echo "Installing ai-separator needs uv: brew install uv, or see https://docs.astral.sh/uv/." >&2
  exit 1
fi

repo=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$dir"
dir=$(cd "$dir" && pwd) # uv and the link below must agree on a relative <dir>
# uv rebuilds a non-editable project only when pyproject.toml changes: reinstall the CLI itself
# so edits to its code reach the installed copy.
UV_PROJECT_ENVIRONMENT="$dir" uv sync --locked --no-dev --extra separator --no-editable \
  --reinstall-package ai-separator --project "$repo/tools/ai-separator"
mkdir -p "$HOME/.local/bin"
ln -sf "$dir/bin/ai-separator" "$HOME/.local/bin/ai-separator"
"$dir/bin/ai-separator" --check --download
echo "Installed ai-separator in $dir, linked as ~/.local/bin/ai-separator."
case ":$PATH:" in
  *":$HOME/.local/bin:"*) ;;
  *) echo "Add ~/.local/bin to your PATH to run it as ai-separator." ;;
esac

# Encore no longer runs the AI worker it used to install; this never deletes it.
case $(uname -s) in
  Darwin) old="$HOME/Library/Application Support/Encore/ai-worker" ;;
  *) old="${XDG_CONFIG_HOME:-$HOME/.config}/Encore/ai-worker" ;;
esac
if [ -d "$old" ]; then
  echo "Encore no longer uses the AI worker in $old: you can delete that folder."
fi
