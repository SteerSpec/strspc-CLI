# Validate rules

Back to the [README](../README.md).

## Validate rules

```bash
strspc lint rules/ --strict                    # schema and structure of each entity file
strspc realm validate --dir rules/ --recursive # manifest, EUID uniqueness, sub-realms, pins, inheritance
strspc diff rules/ --base origin/develop       # lifecycle transitions vs. a git ref
strspc diff rules/ --pr 42                     # ... or vs. a PR base (needs gh auth)
strspc check --static-only                     # resolve sources, verify hashes and references
```

These implement the checks of
[SPEC §7](https://github.com/SteerSpec/strspc-manager/blob/v1.57.0/docs/SPEC.md#7-cicd-workflows). `lint`,
`realm validate` and `diff` take `--strict`, which treats warnings as errors, and `--json`; `check`
takes `--format json`. `lint --cross-ref` adds
cross-file reference checks in directory mode. `diff` exits 0 when all checks pass and 1 on a
violation. `lint`, `diff` and `realm validate` exit 4 when `--json` output can't be written.
`realm validate` takes the Realm directory as a path or with `--dir`, as `realm init` and
`realm add` do; it defaults to `./rules`.

**Schemas.** `lint` and `realm validate` use the schemas of the `dev.steerspec.core` version the realm
pins, so a schema change reaches a realm when it bumps its pin. A realm with no pin uses the latest
published schemas, and a realm's own `_schema/` never decides validation. Only core itself and
sub-realms may go without a pin (RLM-031): `realm validate` reports RM034, an error, for any other
realm with none. `lint` reads the pin from
`realm.json` in the directory it's given, or in the file's directory. A sub-realm uses its parent's
schemas, with one exception: under a parent, or a realm above it, that declares no
`dev.steerspec.core`, a sub-realm that pins core itself is checked only against its own pin, also when
linting or validating its parent. Under a realm that declares core, a sub-realm's own pin is a repeat
it must not make (RM032, under Dependencies below) and is not used. `lint --core-version <X.Y.Z|latest>`
uses the schemas of that core release for every realm it lints, sub-realms included, for this run
only, and leaves `realm.json` alone; it can't be combined with `--core`. It prints `Core rules: <release>
(--core-version; realm.json pins core @<ref>)`, naming the ref of the realm's core source as written
(`@latest` included), or `version <X.Y.Z>` for a local one; to stderr with `--json`.

`realm validate --core-version <X.Y.Z|latest>` validates against that core release for the run, and
prints the same line. It uses the release's schemas for the realm and its sub-realms, and moves the realm's
`github://` core dependency to the release when it resolves the realm (Inheritance below), so an
`inherits` or `overrides` naming a rule of that release resolves. The Dependencies checks still judge
`realm.json` as written, and nothing is written. The realm must depend on core from GitHub. That
requirement, a branch, a commit, a prerelease and a failed `latest` lookup all exit 2. It can't be
combined with `--core`.

**Realm-level checks.** When the directory, or the file's directory, holds a `realm.json`, `lint` also runs
the checks that need the Realm, as `realm validate` does: a `standard` note resolves against the
standards declared around it (RL031), and the rules of a Standard Realm, or of a code Realm, meet the
rules of their kind (RL033 to RL041, RL045, RL047). A Standard Realm rule that declares `overrides` is
RL047 (STDRLM-022), unless it is Abandoned, Retired or Terminated. Each sub-realm is judged by its own manifest. A single
file gets only its own findings, and `--cross-ref` only those of the files directly in the directory. A
directory without a `realm.json` isn't a Realm root and gets none of these checks.

**Citations of Draft rules.** A Published or Implemented rule whose body cites a Draft rule of its
Realm tree is RL046, an error (RULST-013): it entered Published citing a rule that may still change.
It compares rules across files, so `lint --cross-ref` and `realm validate --recursive` report it;
`lint` file by file and `realm validate` without `--recursive` don't. A note on a Published or
Implemented rule that cites a Draft rule of its Realm tree is RL048 (NTE-045), reported the same
way: unlike the rule's body, a note can change after the rule is published. It is an Info while
NTE-045 is Draft in the pinned core, also under `--strict`.

For RL046, RL048 and RD034, a body or note cites a rule by its ID, qualified (`realm:ID`, such as
<!-- strspc-refs: ignore -->
`dev.lib:ACCT-001`) or not. A range such as `ACCT-001 to ACCT-003` cites every rule in it. An ID
matches only between word boundaries, in any script, and a hyphen or an underscore is not a boundary
<!-- strspc-refs: ignore -->
(RUL-029): `XACCT-001` and `ACCT-001_v2` don't cite `ACCT-001`.

**Realm license.** `realm validate` reports RM031, an error, for a `license` that is neither an SPDX
license identifier, such as `Apache-2.0`, nor `LicenseRef-` followed by letters, digits, dots and
hyphens (RLMMNFST-016).

**Dependencies.** `realm validate` compares the realm with the dependencies it pins, so it fetches them
and needs network access unless they're cached. It reports a pin that disagrees with its source tag or
the dependency's manifest, and a `_schema/` file that differs from the pinned `dev.steerspec.core`.
A sub-realm inherits its parent's dependencies and must not declare one of them again: `realm
validate --recursive` reports such a repeat as RM032, an error (RLM-027), and resolution keeps the
parent's entry: a repeated `dev.steerspec.core` pin is ignored when schemas are chosen, as Schemas
above describes.

**Inheritance.** `realm validate` also resolves the realm as `check` does, with or without
`--recursive`, and reports what only resolving it finds: an `inherits` or `overrides` that names nothing
(RR013, RR015), a bare `overrides` target that names no rule of the Realm tree but one of an inherited
entity outside it, which must be written `<realm-id>:<EUID>-NNN` (RR031, RUL-043), an override
visibility forbids (RR023), an entity wider than the one it inherits
(RR024), a sub-entity wider than a container whose visibility comes through inheritance (RR026), and
the other realm-resolve codes. An entity that declares no `visibility` takes the narrowest one declared
by an entity it reaches through `parent` and `inherits`, and is `public` only when none declares one
([SPEC §2.2](https://github.com/SteerSpec/strspc-manager/blob/v1.57.0/docs/SPEC.md#22-entity)). A dependency it can't reach (an invalid source, a missing
directory or manifest, a failed fetch: RR001, RR002, RR012) stays a warning, as realm-lint's RM016
does, so that it still runs offline. A dependency it reaches but whose files don't load is an error,
as in `check`, and `--strict` makes every
resolver warning an error. `lint` checks each file alone, so it reports none of these.

**Diff.** `diff` compares the files the resolver reads: every `.json` file but `realm.json`, outside
`_schema/` directories, whatever their name. It reads the base at the path as given and refuses a
link on the way to it, a linked entity file or directory in the tree, on either side, and a submodule.
In directory mode it also compares the Realms of the two trees: their kinds, Realm Notes and
dependency sources (RD028 to RD031). It also lists, as RD034 (an Info that never fails the diff, also
under `--strict`), each note, Realm Note or rule body the change left as it was that cites a rule it
moved: a rule whose body changed, that a rule now supersedes, or that became Retired or Terminated,
in the same Realm tree. Check that such text still reads right. Deleting a file that holds no entity isn't RD005. Adding,
changing or removing `inherits` on an entity that declares no `visibility` is RD020, an Info, as its
visibility follows the inherited entity. A Realm manifest's `version` may not go down
(RLMMNFST-019): RD035, an error, reports one lower than the base held at its path or, for a manifest
moved or added, than the base manifests of its realm ID that head no longer holds, and reports the
highest version head declares for a realm ID when it is lower than the highest the base declares. An
`added_by` changed from a contributor identifier to one of another contributor is RD037 (CTRB-011). RD007 and RD009 also check each changed contained entity (a sub-entity), and RD009
requires a later `rule_set.timestamp` when the version rises; `lint` reports a timestamp not written
as `YYYY-MM-DDThh:mm:ssZ` as RL053 (RSTVRS-006). Changing an `applies_to` note once its rule has
left Draft is RD036 (NTE-048). A note or Realm Note, other than a `structured` one, that a change adds,
or whose content or type it changes, and leaves over 800 Unicode code points is RD038, an error
(NTE-050); a long note the change leaves as it is, moves or reattributes is not reported.

**Supersession.** `lint` reports, as errors, a `supersedes` that names a Draft or Abandoned rule of the
entity (RL054, RUL-033), a rule that supersedes itself, directly or through others (RL055,
RUL-034), and a Published rule that a Published, Implemented, Retired or Terminated rule supersedes
(RL056, RULST-014): promoting the new rule leaves the old one Published.

**Overrides.** `lint` reports, as an error, a rule that isn't Abandoned, Retired or Terminated and
overrides a rule of the scanned files that itself declares `overrides` (RL057, RUL-026). A target in a
dependency is left to resolution, which reports it as RR029.

**Manifest notices.** `realm validate` reports, as Info that `--strict` keeps Info, two
`realm.contributors` entries with the same `github_id` (RM036) and a `realm.json` without a `hash`
(RM037, RLMMNFST-013), which `strspc realm rehash` adds.

**Core realm.** The core realm defines the schemas, so it has nothing to pin. Pass `--core` to validate
it against its own `_schema/`:

```bash
strspc realm validate rules/core --recursive --strict --core
strspc lint rules/core --strict --core
```

## Validate rule citations

`strspc refs` checks the rule identifiers that text files cite, such as agent prompts, READMEs and
docs, against the rules in `.strspc/config.yaml` and the realm dependencies they pin:

```bash
strspc refs                                    # Markdown files, ignoring what .gitignore ignores
strspc refs docs .claude --strict              # only these directories; warnings fail
strspc refs --include '*.yml' --exclude 'docs/archive/**'
strspc refs --ignore SHA-256 --allow-state R,T # strspc-refs: ignore
strspc refs --format github                    # annotations; --json for diagnostics as JSON
strspc refs --core-version 1.25.0              # against that core release, for this run only
```

`--core-version <X.Y.Z|latest>` judges the citations against another `dev.steerspec.core` release, as
`check --core-version` resolves the rules ([Try another core release](check.md#try-another-core-release)):
the config's core source and the realm's core dependency both move, and neither file is written. It
prints `Core rules: <release> (--core-version; the config pins <pin>)` after the findings, to stderr
with `--json` or `--format github`. A branch, a commit, a prerelease, a failed `latest` lookup, or a
config without a `github://` core source exits 2.

| Code | Cited rule | Default | `--strict` |
| ---- | ---------- | ------- | ---------- |
| RF001 | Doesn't exist, or names a realm that isn't a dependency | error | error |
| RF002 | Abandoned | error | error |
| RF003 | Retired or Terminated, whether or not a rule replaces it | warning | error |
| RF004 | Draft, Published or Implemented, replaced by a rule in I, R or T | error | error |
| RF005 | Draft, Published or Implemented, replaced by a Published rule | warning | error |
| RF006 | Draft | warning | error |
| RF007 | No ID is cited: the text holds the whole body of a rule of five words or more, in any state | error | error |
| RF008 | Not cited by any file of a [coverage set](#check-that-every-rule-is-cited) | error | error |

Text that copies the body of a rule instead of citing it, five words or more, is an error (RF007),
whatever the rule's state. Cite the ID and look the rule up with `strspc rule show`. Committed
`strspc render` output copies every body, so exclude it, for example with `--exclude 'docs/rules/**'`.

The stored `<EUID>-<NNN>` form always matches, in text or code spans, and so does the realm's own
rendered form. An unknown prefix is reported only when it is uppercase and starts with a letter, so
<!-- strspc-refs: ignore -->
`CLAMS-001` is reported and `feat-123` isn't. `SHA-256` has that shape too, so pass it to `--ignore`.
URLs are skipped.

A clause qualified with a declared standard is not a rule citation, whether an entity declares the
standard or a Realm Manifest of a realm in scope lists it under `realm.standards`:
<!-- strspc-refs: ignore -->
`mitre.cwe:CWE-787` passes once the standard `mitre.cwe` is declared. A realm in scope with the same
ID still wins.

A line holding `strspc-refs: ignore` exempts itself and the next line, for a historical mention. Any
comment syntax can carry it:

```markdown
<!-- strspc-refs: ignore -->
RUL-004 was retired in 2026.
```

`.strspc/` and `CHANGELOG.md` are always skipped. A pattern with no slash matches a file name in any
directory, and `dir/**` matches everything under `dir`. A file named as an argument is scanned
whatever its extension. `refs` exits 0 when clean, 1 on findings, 2 on a configuration or
resolution error and 4 when `--json` output can't be written.

### Check that every rule is cited

A prompt or a guide that lists rule IDs by hand goes stale when a rule is added. A coverage set in
`.strspc/config.yaml` makes `strspc refs` report each rule that none of its files cites:

```yaml
refs:
  coverage:
    - entities: [APP, API]
      files: ['.claude/agents/*.md', 'AGENTS.md']
      states: [D, P, I]   # the default
```

For each set, every rule of `entities`, a rule of a sub-entity counting toward its parent, in one of
`states`, must be cited in at least one file that `files` matches. Each missing rule is an RF008
error on `.strspc/config.yaml` that names the rule, its entity and the set's globs. The findings
come out with the others, in text, `--json` and `--format github`.

- Only the entities of the configured local rule sources and their sub-realms can be named. An
  entity of a dependency or a `github://` source is a configuration error (exit 2).
- `files` globs are relative to the project root and follow the patterns above. A set reads its
  files whatever paths, `--include` and `--exclude` the scan is given, and they need not be
  Markdown. Ignored files (`.gitignore`), links and binary files don't count.
- The Entity files and `realm.json` manifests of the local rule sources and their sub-realms don't
  count either (SPCFGCOV-007): an Entity file names each rule it defines. They aren't read for the
  set, so their own findings come only from the scan. Other files there, such as a README, count.
- A glob that matches no file is a configuration error (exit 2): the set no longer reads what it
  names. Fix or remove the glob. A glob that matches only Entity files and manifests isn't: every
  rule of the set is then RF008, and the message says those files don't count.
- `states`, when given, lists at least one state (SPCFGCOV-004); `states: []` is a configuration
  error (exit 2). Leave it out for D, P and I.
- A set's files are checked for RF001 to RF007 too, even a file the scan doesn't select. A file
  that the scan and a set both read, or that two sets read, is checked once, so no finding is
  reported twice.

Leave out a file that loads its rules at run time with `strspc rule show`: it cites no ID.

## Understand a diagnostic

```bash
strspc explain RM006                         # what a code means and how to fix it
strspc explain --list                        # every code, with its title
strspc lint rules/ --explain                 # explain findings as they are reported
```

`--explain` works on `lint`, `diff`, `realm validate` and `check`. Text output explains each code once,
under its first occurrence. JSON output adds an `explanation` object to every diagnostic.
`strspc check --format github` rejects the flag, because annotations cannot carry the text.

`strspc explain --list --json` prints every code with its title, description, fix, module and
severity. Each release also carries that list as `strspc-CLI_<version>_diagnostics.json`, covered
by the release's checksums file, so a tool can read the codes of a given version without running
it. The CLI's own codes are the ones whose module is `strspc`.
