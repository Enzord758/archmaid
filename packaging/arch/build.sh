#!/usr/bin/env bash
# Build archmaid-git and archmaid-gui-git outside the checkout.
#
# makepkg writes pkgver()'s result back into the PKGBUILD it builds from
# (pkgver=r0.0000000 becomes r969.6ab11c4), and that cannot be turned off.
# Built in place, the tracked PKGBUILD shows up as changed after every build.
# This script copies PKGBUILD and archmaid.install into a new scratch folder
# and runs makepkg there, so only the copy is rewritten.
#
#   packaging/arch/build.sh        build; the packages stay in the folder it prints
#   packaging/arch/build.sh -si    build and install both (makepkg asks for sudo)
#
# Every argument goes to makepkg unchanged. ARCHMAID_REPO and
# ARCHMAID_FRAGMENT pass through as with a plain makepkg (see README.md); by
# default the PKGBUILD clones main from GitHub. ARCHMAID_PKGBUILD_DIR names
# the build folder instead of a new one from mktemp.
set -euo pipefail

here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
if [[ ${ARCHMAID_PKGBUILD_DIR:-} ]]; then
	dir=$ARCHMAID_PKGBUILD_DIR
	mkdir -p -- "$dir"
else
	dir=$(mktemp -d "${TMPDIR:-/tmp}/archmaid-pkgbuild.XXXXXX")
fi
if [[ $dir -ef $here ]]; then
	echo "build.sh: the build folder is $here itself, where makepkg would rewrite the tracked PKGBUILD" >&2
	exit 2
fi

cp -- "$here/PKGBUILD" "$here/archmaid.install" "$dir/"
echo "build.sh: building in $dir"
cd -- "$dir"
makepkg "$@"
echo "build.sh: the packages are in $dir"
