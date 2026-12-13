#!/usr/bin/env bash
# Check the browser extension's zips against the targets exo.config.ts
# declares, and publish which browsers the extensions job uploads.
#
#   scripts/ci/browser-ext-zips.sh extensions/browser/.exo/zip.json
#
# zip.json is `exo zip --json`: one entry per declared target, so the
# config's browser list is Exo's own reading of it. Fails with an error
# annotation when a target did not zip, its zip is gone, its name misses the
# upload glob (ctxt-browser-*-<browser>*.zip), it lacks LICENSE or
# THIRD_PARTY_NOTICES.txt at its root, chrome is not declared (exo check runs
# on it), or a target has no upload step in ci.yml. When
# GITHUB_OUTPUT is set, writes <browser>=true|false for each uploaded browser.
set -euo pipefail

# Browsers ci.yml has an upload step for; the first is required.
uploaded=(chrome firefox)

# Files every browser zip carries at its root (the build writes them into
# public/, which exo copies into each target).
required=(LICENSE THIRD_PARTY_NOTICES.txt)

[ $# -eq 1 ] || {
	echo "usage: $0 <exo zip --json output>" >&2
	exit 2
}
json=$1

fail() {
	echo "::error title=Browser extension zips::$*"
	exit 1
}

[ -f "$json" ] || fail "$json not found: run make zip-browser-ext first"
jq -e 'type == "array"' "$json" >/dev/null 2>&1 || fail "$json is not exo zip --json output"
[ "$(jq length "$json")" -gt 0 ] || fail "exo zip reported no targets"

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
	declared+=("$browser")
	echo "ok: $browser $(basename "$zip")"
done < <(jq -r '.[] | [.browser, (.ok | tostring), (.zipPath // ""), (.error // "")] | join("\u001f")' "$json")

has() {
	local b
	for b in "${declared[@]}"; do [ "$b" = "$1" ] && return 0; done
	return 1
}
has "${uploaded[0]}" || fail "${uploaded[0]} is not declared in exo.config.ts browsers: exo check runs on it"

if [ -n "${GITHUB_OUTPUT:-}" ]; then
	for b in "${uploaded[@]}"; do
		if has "$b"; then echo "$b=true"; else echo "$b=false"; fi
	done >>"$GITHUB_OUTPUT"
fi
