# Making a release

Maintainer notes. Installed copies update themselves with `wirewake update`, which accepts a
release only if its checksum list is signed with your key.

## Once: make the signing key, before the first release

```sh
go run ./scripts/release keygen
git add internal/update/pubkey.txt && git commit -m "Add the release signing public key"
```

- The private key goes to `~/.config/wirewake-release/release.key` (or `$WIREWAKE_RELEASE_KEY`),
  readable only by you. **Back it up privately.** Anyone with it can publish updates that
  installed copies accept. If you lose it, installed copies can no longer take updates and
  people must reinstall by hand.
- If `internal/update/pubkey.txt` ever does not match your key (for example after starting
  from a fresh copy of the code), `go run ./scripts/release pubkey` writes the right one
  from your private key, and `scripts/release.sh` refuses to run until they match.
- Only the public half is in the code. A copy built without it cannot verify updates, so
  commit it *before* publishing the first release; copies people build from earlier code
  would never be able to update.

## Each release

1. Change `version` in `cmd/wirewake/main.go`, add the version to `CHANGELOG.md`, commit.
2. `scripts/release.sh 0.2` checks that the tree is clean and the checks pass, then writes
   `wirewake-v0.2.zip`, ready-built programs `wirewake-v0.2-linux-amd64` and `-arm64`,
   `SHA256SUMS` (listing all three) and `SHA256SUMS.sig` to `release/` (ignored by git).
   The zip is `git archive` of the commit, so it holds exactly what is committed. The
   programs are built from the same clean tree with `CGO_ENABLED=0`, so they need nothing
   installed. The script needs Go and `sha256sum` on your computer, not on users'.
3. Publish what it prints:

   ```sh
   git tag v0.2 && git push origin v0.2
   gh release create v0.2 release/* --title "Wirewake v0.2" --notes-file CHANGELOG.md
   ```

### In one step

`scripts/release.sh --publish 0.4` does step 2, then pushes your branch, tags the commit,
pushes the tag and creates the GitHub release with that version's part of `CHANGELOG.md`
as the notes. It needs the `gh` command, signed in (`gh auth login`), and it asks before it
pushes anything (`-y` skips the question). It checks first that the tag and the release do
not exist already, so a second run cannot overwrite a published version. If you answer no,
the files in `release/` stay ready and nothing is pushed.

Do not mark a release a draft or pre-release unless you want installed copies to ignore it:
they only look at the latest full release. The asset names must stay exactly as above.
