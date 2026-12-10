#!/bin/sh
# Prepare a signed release of the committed code: the source zip, its checksums
# and the signature, in release/. By itself it publishes nothing.
#   scripts/release.sh 0.2
# With --publish it then also pushes the branch, tags the commit, pushes the tag
# and creates the GitHub release (needs the gh command, signed in), using this
# version's part of CHANGELOG.md as the notes. It asks first; -y skips the question.
#   scripts/release.sh --publish 0.2
# Needs: a clean git tree, the version set in cmd/wirewake/main.go and
# CHANGELOG.md, and the signing key (see: go run ./scripts/release keygen).
set -eu
publish=0 yes=0 v=""
for arg in "$@"; do
	case $arg in
	--publish) publish=1 ;;
	-y | --yes) yes=1 ;;
	-*) echo "unknown option $arg" >&2; exit 2 ;;
	*) [ -z "$v" ] || { echo "usage: $0 [--publish [-y]] VERSION" >&2; exit 2; }; v=$arg ;;
	esac
done
[ -n "$v" ] || { echo "usage: $0 [--publish [-y]] VERSION   (for example 0.2)" >&2; exit 2; }
case $v in *[!0-9.]* | "") echo "VERSION is digits and dots, such as 0.2" >&2; exit 2 ;; esac
cd "$(dirname "$0")/.."
key=${WIREWAKE_RELEASE_KEY:-$HOME/.config/wirewake-release/release.key}

[ -z "$(git status --porcelain)" ] || { echo "There are uncommitted changes. Commit them first: a release is the committed code." >&2; exit 1; }
grep -q "^var version = \"$v\"\|version *= \"$v\"" cmd/wirewake/main.go || { echo "cmd/wirewake/main.go does not say version \"$v\"." >&2; exit 1; }
grep -q "^## v$v\|^## $v\|^## \[$v\]" CHANGELOG.md || { echo "CHANGELOG.md has no entry for $v." >&2; exit 1; }
grep -qE '^[0-9a-f]{64}$' internal/update/pubkey.txt || { echo "No signing key is set in internal/update/pubkey.txt (go run ./scripts/release keygen)." >&2; exit 1; }
[ -r "$key" ] || { echo "Cannot read the signing key $key." >&2; exit 1; }
go run ./scripts/release verify -key "$key" || exit 1 # the code must hold the key that signs, or no installed copy could verify the release

# Everything that could stop publishing is checked now, before any work is done.
if [ "$publish" = 1 ]; then
	command -v gh >/dev/null || { echo "--publish needs the GitHub command line tool (gh), signed in with: gh auth login" >&2; exit 1; }
	gh auth status >/dev/null 2>&1 || { echo "gh is not signed in. Run: gh auth login" >&2; exit 1; }
	branch=$(git symbolic-ref --short -q HEAD) || { echo "--publish needs a branch checked out, not a detached commit." >&2; exit 1; }
	git remote get-url origin >/dev/null 2>&1 || { echo "There is no git remote called origin to push to." >&2; exit 1; }
	if git rev-parse -q --verify "refs/tags/v$v" >/dev/null; then
		[ "$(git rev-parse "v$v^{commit}")" = "$(git rev-parse HEAD)" ] || { echo "Tag v$v already exists on a different commit." >&2; exit 1; }
	fi
	if gh release view "v$v" >/dev/null 2>&1; then echo "A GitHub release v$v already exists." >&2; exit 1; fi
	notes=$(mktemp) && trap 'rm -f "$notes"' EXIT
	# This version's section of the changelog, without its heading.
	awk -v v="$v" 'BEGIN { want = "^## (v|\\[)?" v "(\\])?$" } $0 ~ /^## / { on = ($0 ~ want); next } on' CHANGELOG.md | sed -e :a -e '/^[[:space:]]*$/{$d;N;ba' -e '}' | sed '/./,$!d' >"$notes"
	[ -s "$notes" ] || { echo "CHANGELOG.md has an entry for $v but nothing under it." >&2; exit 1; }
fi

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

if [ "$publish" = 0 ]; then
	cat <<DONE

Ready in release/:  $zip  wirewake-v$v-linux-amd64  wirewake-v$v-linux-arm64  SHA256SUMS  SHA256SUMS.sig

To publish (or run this again with --publish):
  git push origin $(git symbolic-ref --short -q HEAD || echo main)
  git tag v$v && git push origin v$v
  gh release create v$v release/* --title "Wirewake v$v" --notes-file CHANGELOG.md
DONE
	exit 0
fi

echo
echo "Ready in release/:  $zip  wirewake-v$v-linux-amd64  wirewake-v$v-linux-arm64  SHA256SUMS  SHA256SUMS.sig"
echo
echo "Publishing will: push branch $branch, tag $(git rev-parse --short HEAD) as v$v, push the tag, and create the GitHub release with these notes:"
sed 's/^/    /' "$notes"
if [ "$yes" = 0 ]; then
	printf 'Publish Wirewake v%s now? [y/N] ' "$v"
	read -r answer || answer=n
	case $answer in y | Y | yes) ;; *) echo "Not published. The files in release/ are ready; run this again with --publish when you are."; exit 0 ;; esac
fi
git push origin "$branch"
git rev-parse -q --verify "refs/tags/v$v" >/dev/null || git tag "v$v"
git push origin "v$v"
gh release create "v$v" release/* --title "Wirewake v$v" --notes-file "$notes"
echo "Published v$v."
