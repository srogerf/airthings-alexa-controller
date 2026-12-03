#!/bin/sh
# Install an unpacked release. Never overwrite an existing config or start it.
set -eu
umask 077
root=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
prefix=
config_source=
while [ "$#" -gt 0 ]; do
  case "$1" in
    --prefix) [ "$#" -ge 2 ] || exit 2; prefix=$2; shift 2 ;;
    --config) [ "$#" -ge 2 ] || exit 2; config_source=$2; shift 2 ;;
    --help|-h) echo 'Usage: install.sh --prefix DIRECTORY [--config PRIVATE_CONFIG]'; exit 0 ;;
    *) echo 'Unknown installer argument' >&2; exit 2 ;;
  esac
done
[ -n "$prefix" ] || { echo '--prefix is required' >&2; exit 2; }
[ -f "$root/VERSION" ] && [ -f "$root/SHA256SUMS" ] || { echo 'Run install.sh from a built release' >&2; exit 1; }
version=$(cat "$root/VERSION")
case "$version" in ''|.|..|*[!A-Za-z0-9._-]*) echo 'Invalid release version' >&2; exit 1 ;; esac
(cd "$root" && sha256sum -c SHA256SUMS >/dev/null)
if [ -n "$config_source" ]; then
  [ -f "$config_source" ] || { echo 'Private config source is not a regular file' >&2; exit 1; }
  config_source=$(CDPATH= cd -- "$(dirname -- "$config_source")" && pwd)/$(basename -- "$config_source")
fi
mkdir -p -- "$prefix"
prefix=$(CDPATH= cd -- "$prefix" && pwd)
case "$prefix/" in "$root/"*) echo 'Install prefix must be outside the unpacked release' >&2; exit 1 ;; esac
if [ -e "$prefix/current" ] && [ ! -L "$prefix/current" ]; then
  echo 'Existing current path is not a release symlink' >&2; exit 1
fi
mkdir -p -- "$prefix/releases" "$prefix/config" "$prefix/bin" "$prefix/config/.controller-locks" "$prefix/state"
destination="$prefix/releases/$version"
if [ -e "$destination" ]; then
  [ -f "$destination/SHA256SUMS" ] && cmp -s "$root/SHA256SUMS" "$destination/SHA256SUMS" || { echo 'That version already exists with different contents' >&2; exit 1; }
  (cd "$destination" && sha256sum -c SHA256SUMS >/dev/null)
else
  staging="$prefix/releases/.install-$$"
  mkdir -- "$staging"
  trap 'rm -rf -- "$staging"' EXIT HUP INT TERM
  cp -R -- "$root/." "$staging/"
  mv -- "$staging" "$destination"
  trap - EXIT HUP INT TERM
fi
if [ ! -e "$prefix/config/config.json" ] && [ ! -L "$prefix/config/config.json" ]; then
  if [ -n "$config_source" ]; then
    cp -- "$config_source" "$prefix/config/config.json"
  else
    cp -- "$destination/config/config.example.json" "$prefix/config/config.json"
  fi
  chmod 600 "$prefix/config/config.json"
fi
for name in controller plugins run monitor validate evaluate run-once install-service install-cron cron-run daemon-control stop-daemon start stop status; do
  cp -- "$destination/bin/$name" "$prefix/bin/$name"
  chmod 755 "$prefix/bin/$name"
done
link="$prefix/.current-$$"
ln -s -- "$destination" "$link"
mv -Tf -- "$link" "$prefix/current"
echo "Installed $version in $prefix; existing configuration preserved. Nothing started."
