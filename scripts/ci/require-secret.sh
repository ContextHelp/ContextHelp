#!/usr/bin/env bash
# Fail a CI job early, and clearly, when a secret it needs is not set.
#
#   NAME=${{ secrets.NAME }} scripts/ci/require-secret.sh NAME "<how to provide it>"
#
# A missing secret otherwise surfaces steps later as an unrelated error
# (an empty token reads as "Input required and not supplied"). Prints a
# GitHub error annotation naming the secret and the fix; never the value.
set -euo pipefail

[ $# -eq 2 ] || {
	echo "usage: $0 <NAME> <how to provide it>" >&2
	exit 2
}
name=$1
how=$2
[[ "$name" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] || {
	echo "require-secret: invalid name '$name'" >&2
	exit 2
}

if [ -z "${!name:-}" ]; then
	echo "::error title=Missing secret $name::$name is not set for this run: $how. Pull requests from forks get no secrets."
	exit 1
fi
echo "ok: $name is set"
