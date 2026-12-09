#!/bin/sh
# Prepare a signed release of the committed code: the source zip, its checksums
# and the signature, in release/. It only prepares; it publishes nothing.
#   scripts/release.sh 0.2
# Needs: a clean git tree, the version set in cmd/wirewake/main.go and
# CHANGELOG.md, and the signing key (see: go run ./scripts/release keygen).
set -eu
[ $# -eq 1 ] || { echo "usage: $0 VERSION   (for example 0.2)" >&2; exit 2; }
v=$1
case $v in *[!0-9.]* | "") echo "VERSION is digits and dots, such as 0.2" >&2; exit 2 ;; esac
cd "$(dirname "$0")/.."
key=${WIREWAKE_RELEASE_KEY:-$HOME/.config/wirewake-release/release.key}

[ -z "$(git status --porcelain)" ] || { echo "There are uncommitted changes. Commit them first: a release is the committed code." >&2; exit 1; }
grep -q "^var version = \"$v\"\|version *= \"$v\"" cmd/wirewake/main.go || { echo "cmd/wirewake/main.go does not say version \"$v\"." >&2; exit 1; }
grep -q "^## v$v\|^## $v\|^## \[$v\]" CHANGELOG.md || { echo "CHANGELOG.md has no entry for $v." >&2; exit 1; }
grep -qE '^[0-9a-f]{64}$' internal/update/pubkey.txt || { echo "No signing key is set in internal/update/pubkey.txt (go run ./scripts/release keygen)." >&2; exit 1; }
[ -r "$key" ] || { echo "Cannot read the signing key $key." >&2; exit 1; }
go run ./scripts/release verify -key "$key" || exit 1 # the code must hold the key that signs, or no installed copy could verify the release

out=$(./scripts/check.sh 2>&1) || { echo "$out" | tail -8 >&2; echo "The checks failed; nothing was prepared." >&2; exit 1; }
echo "$out" | tail -1
[ -z "$(git status --porcelain)" ] || { echo "The checks changed files (the built page?). Commit that, then run this again." >&2; exit 1; }

rm -rf release && mkdir release
zip="wirewake-v$v.zip"
git archive --format=zip --prefix=wirewake/ -o "release/$zip" HEAD
# Ready-built programs, so installing and updating need no Go. Static, no CGO.
for arch in amd64 arm64; do
	CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "release/wirewake-v$v-linux-$arch" ./cmd/wirewake
done
if [ "$(go env GOARCH)" = amd64 ] && [ "$(go env GOOS)" = linux ]; then
	[ "$(release/wirewake-v$v-linux-amd64 -version)" = "wirewake $v" ] || { echo "The built program does not report version $v." >&2; exit 1; }
fi
(cd release && sha256sum "$zip" "wirewake-v$v-linux-amd64" "wirewake-v$v-linux-arm64" >SHA256SUMS)
go run ./scripts/release sign -key "$key" release/SHA256SUMS

# Prove it before anyone else has to: the checksum and signature must verify.
(cd release && sha256sum -c SHA256SUMS >/dev/null)

cat <<DONE

Ready in release/:  $zip  wirewake-v$v-linux-amd64  wirewake-v$v-linux-arm64  SHA256SUMS  SHA256SUMS.sig

To publish (after pushing the commit):
  git tag v$v && git push origin v$v
  gh release create v$v release/* --title "Wirewake v$v" --notes-file CHANGELOG.md
DONE
