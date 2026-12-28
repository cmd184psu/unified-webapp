#!/bin/sh
# Installs the JavaScript tools of one folder, and only when its package-lock.json changed.
# AgentFlow's copies link node_modules to another checkout: npm ci through such a link empties the
# folder every other build is using, so a link is only ever used as it is or replaced, never installed into.
set -eu
dir=$1
stamp=$2
modules=$dir/node_modules
if ! cmp -s "$dir/package-lock.json" "$modules/.installed-lock"; then
  if [ -L "$modules" ]; then
    rm "$modules"
  fi
  npm ci --prefix "$dir"
  mkdir -p "$modules"
  cp "$dir/package-lock.json" "$modules/.installed-lock"
fi
touch "$modules/$stamp"
