# Branching and releases

Back to the [README](../README.md).

Releases are automated with
[release-please](https://github.com/googleapis/release-please) (version bumps and changelog) and
[goreleaser](https://goreleaser.com/) (cross-platform binaries):

1. Pull requests target `develop` and are squashed, so the title becomes the commit release-please
   reads.
2. Merging `develop` into `main`, with a merge commit to keep the conventional commits, triggers a
   release pull request.
3. Merging that pull request creates the release as a draft and pushes its tag, and the tag
   triggers goreleaser (`.github/workflows/release.yml`).

### How a release is published

release-please creates each release as a draft and pushes its tag itself (`"draft"` and
`"force-tag-creation"` in `release-please-config.json`), with the steerspec-sync App's token: a
tag pushed with `GITHUB_TOKEN` wouldn't start a workflow. release-please pushes the tag before it
creates the draft, so the `Release` workflow first waits, up to 5 minutes, for the tag's release.
goreleaser never creates the release: it finds release-please's draft by its name, the tag. The
workflow then:

1. builds the archives with goreleaser and uploads them, `diagnostics.json` and the checksums to
   that draft, keeping release-please's notes (`release.use_existing_draft` in `.goreleaser.yml`);
2. attests the archives and the checksums (`attest-build-provenance`);
3. attaches the Homebrew cask goreleaser generated, `strspc.rb`, to the draft;
4. publishes the release (`gh release edit --draft=false`);
5. in a separate job, pushes the cask of the latest published release to `SteerSpec/homebrew-tap`.
   Its URLs point at the release's assets, which a draft doesn't serve, so this comes last.

Until step 4 the release is a draft: it isn't `latest`, so `setup-strspc`, `strspc doctor` and
anything else that resolves the latest release keep the previous one, and its assets aren't
downloadable without access to the repository. Assets can't be added to a release once it is
published and immutable, which is why everything is uploaded first.

**If the workflow fails**, the tag exists and the release stays a draft (or, if the failure came
after step 4, is published without a current cask). Re-run the failed run: on a draft, goreleaser
fills it again, replacing its assets, and the release is attested and published; on a published
release, the build steps are skipped and only the cask is pushed again, from the `strspc.rb` asset.
Each step can run twice: publishing a published release and pushing an unchanged cask do nothing.
The release job has one concurrency group per tag: runs for different tags neither wait for nor
cancel each other, and re-runs for the same tag run one at a time and are never cancelled.

The cask job has a single concurrency group of its own. Whichever tag started it, it pushes the cask
of the latest published release, and it skips the push when that release has no `strspc.rb` asset,
as releases made before this flow don't. Because every cask run pushes the same cask, a pending cask
run that the concurrency group drops has no effect: the run that does execute pushes the latest
release's cask. For the same reason, a run started by an older tag never rolls the tap back. The
push names the sha of the cask it read, so if the tap changes in between, the push fails instead of
overwriting that change.

Don't delete the tag: the `release-tags-immutable` ruleset refuses it, and release-please counts the
draft, which carries the tag, as the release.

**A tag without a release**, such as one pushed by hand, fails the wait. Create its draft, named
after the tag, then re-run the failed run:

```bash
gh release create "$TAG" --draft --verify-tag --title "$TAG" --notes-from-tag
```

> [!IMPORTANT]
> Promote `develop` before merging a release pull request. release-please stops reading at the last
> release commit, by date, so a `feat:` or `fix:` left on `develop` while a release merges is
> dropped from the next release.

The `Release changelog` workflow catches a dropped commit. After every Release Please run, and on
each release pull request, it lists the commits `main` gained since the last release by ancestry,
keeps the types the changelog shows, and checks that `CHANGELOG.md` names each one. Its verdict is
the `release-changelog` status on the release pull request; with no release pull request open, the
workflow run itself fails. Every other pull request into `main`, such as a promotion, gets a
passing `release-changelog` status, so the status can be required on `main`. To restore a dropped
commit, add it to the body of the latest promotion pull request and re-run Release Please:

```text
BEGIN_COMMIT_OVERRIDE
fix(eval): example subject of the skipped commit (#123)
END_COMMIT_OVERRIDE
```

release-please reads that block in place of the promotion's merge commit, so list each skipped
commit, one per paragraph, ending in its `(#<pr>)`.
