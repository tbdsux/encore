#!/bin/sh
# Installs the AI worker (stems and word sync) where Encore looks for it: `bun run worker:install`,
# or `bun run worker:install <dir>`. Outside the repo, so the app never asks for ~/Desktop access.
set -eu

if [ $# -gt 0 ]; then
  dir=$1
else
  case $(uname -s) in
    Darwin) dir="$HOME/Library/Application Support/Encore/ai-worker" ;;
    Linux) dir="${XDG_CONFIG_HOME:-$HOME/.config}/Encore/ai-worker" ;; # the desktop app's data folder
    *)
      echo "There is no default AI worker folder on $(uname -s): run bun run worker:install <dir>." >&2
      exit 1
      ;;
  esac
fi

if ! command -v uv >/dev/null 2>&1; then
  echo "Installing the AI worker needs uv: brew install uv, or see https://docs.astral.sh/uv/." >&2
  exit 1
fi

repo=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$dir"
dir=$(cd "$dir" && pwd) # uv and the check below must agree on a relative <dir>
# uv rebuilds a non-editable project only when pyproject.toml changes: reinstall the worker itself
# so edits to its code reach the installed copy.
UV_PROJECT_ENVIRONMENT="$dir" uv sync --locked --no-dev --extra separator --no-editable \
  --reinstall-package ai-separator --project "$repo/workers/ai-separator"
"$dir/bin/ai-separator" --check --download
echo "Installed the AI worker in $dir. Restart Encore to use it."
