#!/usr/bin/env bash
# Check the browser extension's zips and exo check report against the
# targets exo.config.ts declares, and publish which browsers the extensions
# job uploads.
#
#   scripts/ci/browser-ext-zips.sh extensions/browser/.exo/zip.json extensions/browser/.exo/check.json
#
# zip.json is `exo zip --json`, check.json `exo check --json`: one entry per
# declared target each, so the config's browser list is Exo's own reading of
# it. Fails with an error annotation when a target did not zip, its zip is
# gone, its name misses the upload glob (ctxt-browser-*-<browser>*.zip), it
# lacks LICENSE or THIRD_PARTY_NOTICES.txt at its root, it was not checked,
# failed exo check or was checked without --strict, chrome is not declared,
# or a target has no upload step in ci.yml. When GITHUB_OUTPUT is set,
# writes <browser>=true|false for each uploaded browser.
set -euo pipefail

# Browsers ci.yml has an upload step for; the first is required.
uploaded=(chrome firefox)

# Files every browser zip carries at its root (the build writes them into
# public/, which exo copies into each target).
required=(LICENSE THIRD_PARTY_NOTICES.txt)

[ $# -eq 2 ] || {
	echo "usage: $0 <exo zip --json output> <exo check --json output>" >&2
	exit 2
}
json=$1
check=$2

fail() {
	echo "::error title=Browser extension zips::$*"
	exit 1
}

[ -f "$json" ] || fail "$json not found: run make zip-browser-ext first"
jq -e 'type == "array"' "$json" >/dev/null 2>&1 || fail "$json is not exo zip --json output"
[ "$(jq length "$json")" -gt 0 ] || fail "exo zip reported no targets"
[ -f "$check" ] || fail "$check not found: run make check-browser-ext first"
jq -e 'type == "array"' "$check" >/dev/null 2>&1 || fail "$check is not exo check --json output"

declared=()
# Unit separator, not tab: read collapses runs of whitespace separators,
# which would shift an empty zipPath's neighbour into its place.
while IFS=$'\x1f' read -r browser ok zip err; do
	[ "$ok" = true ] || fail "$browser did not zip: $err"
	[ -f "$zip" ] || fail "$browser zip $zip not found"
	[[ "$(basename "$zip")" == ctxt-browser-*-"$browser"*.zip ]] ||
		fail "$browser zip $(basename "$zip") does not match the upload glob ctxt-browser-*-$browser*.zip"
	listing=$(unzip -Z1 "$zip" 2>/dev/null) || fail "$browser zip $(basename "$zip") is not a readable zip"
	for f in "${required[@]}"; do
		grep -qxF "$f" <<<"$listing" || fail "$browser zip lacks $f at its root: build with the package.json zip scripts"
	done
	known=false
	for b in "${uploaded[@]}"; do [ "$b" = "$browser" ] && known=true; done
	$known || fail "$browser is declared but ci.yml has no upload step for it: add one like ctxt-browser-firefox"
	checked=$(jq -r --arg b "$browser" '[.[] | select(.browser == $b)] | if length == 0 then "missing" elif all(.ok == true) | not then "failed" elif all(.strict == true) | not then "lax" else "ok" end' "$check")
	case $checked in
	missing) fail "$browser was not checked: exo check must cover every declared target" ;;
	failed) fail "$browser failed exo check" ;;
	lax) fail "$browser was not checked with --strict" ;;
	esac
	declared+=("$browser")
	echo "ok: $browser $(basename "$zip")"
	echo "ok: $browser checked (strict)"
done < <(jq -r '.[] | [.browser, (.ok | tostring), (.zipPath // ""), (.error // "")] | join("\u001f")' "$json")

has() {
	local b
	for b in "${declared[@]}"; do [ "$b" = "$1" ] && return 0; done
	return 1
}
has "${uploaded[0]}" || fail "${uploaded[0]} is not declared in exo.config.ts browsers"

if [ -n "${GITHUB_OUTPUT:-}" ]; then
	for b in "${uploaded[@]}"; do
		if has "$b"; then echo "$b=true"; else echo "$b=false"; fi
	done >>"$GITHUB_OUTPUT"
fi
