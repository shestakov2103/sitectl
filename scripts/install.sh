#!/bin/sh
# Installs sitectl on a server: the binary of a GitHub release, checked by sha256, to /usr/local/bin/sitectl.
#
#   curl -fsSL https://raw.githubusercontent.com/shestakov2103/sitectl/main/scripts/install.sh | sh
#   curl -fsSL .../install.sh | sh -s -- v1.2.0        a given version
#
# SITECTL_RELEASES points to another place with the same layout as GitHub releases (tests, a mirror).
set -eu

REPO="shestakov2103/sitectl"
RELEASES="${SITECTL_RELEASES:-https://github.com/$REPO/releases}"
DEST="${SITECTL_DEST:-/usr/local/bin/sitectl}"
VERSION="${1:-}"

say() { printf '%s\n' "$*"; }
fail() { printf 'Ошибка: %s\n' "$*" >&2; exit 1; }

[ "$(id -u)" = 0 ] || fail "запустите от root (sudo sh)"
[ "$(uname -s)" = Linux ] || fail "нужен Linux"

case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) fail "архитектура $(uname -m) не поддерживается: нужна amd64 или arm64" ;;
esac

[ -r /etc/os-release ] || fail "не удалось определить систему: нет /etc/os-release"
# in a subshell: os-release sets VERSION and other names of this script
os_id="$(. /etc/os-release && printf '%s' "${ID:-}")"
os_major="$(. /etc/os-release && printf '%s' "${VERSION_ID%%.*}")"
os_name="$(. /etc/os-release && printf '%s' "${PRETTY_NAME:-${ID:-неизвестно}}")"
case "$os_id" in
	debian) [ "${os_major:-0}" -ge 12 ] 2>/dev/null || fail "нужен Debian 12 или новее, здесь $os_name" ;;
	ubuntu) [ "${os_major:-0}" -ge 24 ] 2>/dev/null || fail "нужна Ubuntu 24.04 или новее, здесь $os_name" ;;
	*) fail "поддерживаются Debian 12+ и Ubuntu 24.04+, здесь $os_name" ;;
esac

if command -v curl >/dev/null 2>&1; then
	get() { curl -fsSL --retry 3 -o "$2" "$1"; }
	latest() { curl -fsSIo /dev/null -w '%{redirect_url}' "$RELEASES/latest"; }
elif command -v wget >/dev/null 2>&1; then
	get() { wget -q -O "$2" "$1"; }
	latest() { wget -S --max-redirect=0 -O /dev/null "$RELEASES/latest" 2>&1 | sed -n 's/^ *[Ll]ocation: *//p' | tr -d '\r' | tail -1; }
else
	fail "нужен curl или wget (apt-get install -y curl)"
fi
command -v sha256sum >/dev/null 2>&1 || fail "нет sha256sum (coreutils)"

if [ -z "$VERSION" ]; then
	url="$(latest || true)"
	VERSION="${url##*/}"
	[ -n "$VERSION" ] || fail "не удалось узнать последнюю версию: $RELEASES/latest"
fi
case "$VERSION" in
	v[0-9]*.[0-9]*.[0-9]*) ;;
	*) fail "версия \"$VERSION\": нужен вид v1.2.3" ;;
esac

asset="sitectl-linux-$arch"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT INT TERM

say "Загружаю sitectl $VERSION ($arch)…"
get "$RELEASES/download/$VERSION/SHA256SUMS" "$tmp/SHA256SUMS" || fail "нет релиза $VERSION"
get "$RELEASES/download/$VERSION/$asset" "$tmp/$asset" || fail "нет файла $asset в релизе $VERSION"

want="$(awk -v f="$asset" '$2 == f || $2 == "*" f { print $1 }' "$tmp/SHA256SUMS")"
[ -n "$want" ] || fail "в SHA256SUMS нет $asset"
got="$(sha256sum "$tmp/$asset" | awk '{ print $1 }')"
[ "$want" = "$got" ] || fail "контрольная сумма не совпала: файл повреждён или подменён, ничего не установлено"

chmod 755 "$tmp/$asset"
mkdir -p "$(dirname "$DEST")"
# next to the target, then one rename: a running sitectl is not cut off
cp "$tmp/$asset" "$DEST.new"
mv -f "$DEST.new" "$DEST"

say "Установлено: $DEST ($("$DEST" version 2>/dev/null || echo "$VERSION"))."
say "Дальше: sitectl init"
