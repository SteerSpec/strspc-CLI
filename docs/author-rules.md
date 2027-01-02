# Author rules

Back to the [README](../README.md).

Author rules through the CLI, which keeps versions and hashes valid. Don't edit entity JSON by hand.

Every command that changes an entity file or a `realm.json` validates it against its schema first,
and leaves it untouched when it doesn't match. That covers `rule`, `note`, `entity`, `realm dep`,
`realm note`, `realm standards`, `realm contributor`, `entity rehash`, `realm rehash` and
`realm rewrite-added-by`, and `realm add-subrealm` for the parent it writes from. `realm dep upgrade` does so before it looks up any release;
with `--check` it only reports, and doesn't validate `realm.json`; it still validates
`.strspc/config.yaml` before reading its pins (see [Realms and dependencies](#realms-and-dependencies)). The
entity files these commands only read are validated the same way before their rules are used: the
one `entity standards list` shows, the one `rule promote` reads the rule from, the parent of
`rule add --sub-entity`, and the `--base` copy of `rule update` and `note update`. Fix a file that doesn't match by hand, and `strspc lint` shows each
violation. The schemas come from the [schema cache](reference.md#schema-cache); when one isn't cached
and can't be fetched, the command fails until you run `strspc schema fetch` online.

```mermaid
flowchart LR
    D["<b>D</b>raft<br/>text may change"]
    A["<b>A</b>bandoned"]
    P["<b>P</b>ublished<br/>text is final"]
    I["<b>I</b>mplemented<br/>enforced"]
    R["<b>R</b>etired"]
    T["<b>T</b>erminated"]

    D -->|rule promote| P
    P -->|rule promote, once verified| I
    I -->|rule retire| R
    R -->|rule terminate| T
    P -->|rule terminate, once superseded or in a Standard Realm| T
    D -->|rule abandon| A

    classDef draft fill:#161B22,stroke:#6E7681,color:#A0A8B1
    classDef published fill:#161B22,stroke:#A0A8B1,color:#E6EDF3
    classDef implemented fill:#3FB950,stroke:#3FB950,color:#0D1117
    class D,A,R,T draft
    class P published
    class I implemented
```

Transitions are forward-only and no state may be skipped
([SPEC §3](https://github.com/SteerSpec/strspc-manager/blob/v1.47.1/docs/SPEC.md#3-rule-lifecycle)).
The one exception is a superseded Published rule, which goes straight to Terminated (RULST-012).
Every change bumps the rule set version: minor when a rule is promoted, retired or
terminated, patch otherwise.

```bash
strspc rule add CFG --body "The CLI MUST write a config file." --added-by github:alice
strspc rule update CFG-001 --body "The CLI MUST write a YAML config file."     # Draft only
strspc rule promote CFG-001                                                    # D → P
strspc note add CFG-001 --type rationale --body "Why." --added-by github:alice
strspc note update CFG-001/01 --body "Corrected."
strspc rule supersede CFG-001 --body "The CLI MUST write a TOML config file." --added-by github:alice  # Draft CFG-002 (strspc-refs: ignore)
strspc rule promote CFG-002                                                    # D → P
strspc rule terminate CFG-001                                                  # P → T (RULST-012)
strspc entity add CFGIO --parent CFG --title "Config I/O"
strspc rule add CFG --sub-entity CFGIO --body "Writes MUST be atomic." --added-by github:alice
strspc entity rehash --all                                     # fix hashes after a bulk import
strspc entity rehash --all --check                             # in CI: exit 1 if any hash is stale
```

`entity rehash --check` writes nothing: it lists each hash `entity rehash` would rewrite, a null one
included, naming the file, the Entity (`RST > RSTVRS` for one contained in `RST`, at any depth) and the
stored and computed hash, and exits 1 when there is any. `lint` reports a wrong hash on any Entity of
a file, contained ones at any depth included, as RL011 (at `RST > RSTVRS/rule_set.hash`), but it
skips a null hash; `--check` also fails on a null one, which `entity rehash` would fill. A contained
Entity's hash is computed over its JSON as `entity rehash` writes it: in a hand-written file that
spells out an empty optional list, such as `"sub_entities": []`, `--check` can call a hash stale that
`lint` accepts, and `entity rehash` rewrites the file to the shape it hashes.

**`diff` refuses an edit to a Published rule.** Commit the promotion, then change the rule's text
by hand: `strspc diff` against the commit exits 1 with RD002. Editing the file by hand also leaves
the version, timestamp and hash stale, so RD007, RD009 and RD008 come with it:

```bash
strspc rule promote CFG-001                                                    # D → P
git add ./rules && git commit -m 'Publish CFG-001'
# Edit the body of CFG-001 in rules/CFG.json, then:
strspc diff rules/ --base HEAD
```

```text
[error] RD007: rule_set.version must be a valid semver and strictly higher than "0.2.0", got "0.2.0" (rules/CFG.json: CFG/rule_set.version)
[error] RD009: rule_set.timestamp must be updated (rules/CFG.json: CFG/rule_set.timestamp)
[error] RD002: rule body is immutable in state "P": supersede the rule to change its body (rules/CFG.json: CFG/CFG-001)
[error] RD008: rule_set.hash mismatch: computed "blake3:…", file has "blake3:…" (rules/CFG.json: CFG/rule_set.hash)

4 error(s), 0 warning(s)
Error: diff found 4 error(s)
```

`rule supersede` is the way to change it, as above.

**Terminating the superseded rule.** A Published rule that a Published, Implemented, Retired or
Terminated rule supersedes is an error for `lint` (RL056, RULST-014). Promote the successor with
`--terminate-superseded`, D → P or P → I, and the Published rule it supersedes moves to Terminated in
the same change (RULST-012); the output and the `--json` report name it under `terminated`. The flag
is off by default. It is refused, with nothing changed and before any verification, when the rule
supersedes no rule, the rule it supersedes isn't Published, or the `supersedes` chain loops
(RUL-034). The verify record of a promotion to Implemented is the successor's alone.

```bash
strspc rule promote CFG-004 --terminate-superseded   # CFG-004 D → P, CFG-001 P → T
```

**Revising in a branch.** Each `rule update` and `note update` adds one to the revision, but `diff`
wants a rule or note the base doesn't hold at revision 0 (RD004, RD015), and one the base holds one
revision past it (RD013). Pass the base `diff` compares with, and the revision is set against it, so
a rule or note added in a branch can be reworded before it merges:

```bash
strspc note update CFG-001/02 --body "Reworded after review." --base origin/develop
strspc rule update CFG-003 --body "The CLI MUST write a YAML config file." --base origin/develop # strspc-refs: ignore
```

**Verifying before Implemented (experimental).** A rule should reach Implemented only once the code
complies. `rule verify` audits the current code against named rules, not a diff: it sends every
tracked file (or those matching `--path`, minus any `--exclude`) to the configured AI provider, with
numbered lines, and reports per rule `compliant` or `violated`, each with an explanation, a confidence
and the lines it rests on, or `not_applicable` or `unknown`. Something a rule requires that no file
has counts as a violation. It exits 1 when a rule is violated or couldn't be judged. Run `--dry-run`
first: it sizes the run without sending anything.

```bash
strspc rule verify CFG-003 --path src --dry-run   # files, tokens, requests
strspc rule verify CFG-003 --path src --effort high
strspc rule promote CFG-003 --path src            # verifies again, then P → I
```

**The promotion gate.** `rule promote` runs the same verification before it takes a rule from
Published to Implemented, with the same `--path`, `--exclude`, `--effort`, `--model` and
`--no-cache` flags, and refuses (exit 1) unless the code is judged `compliant` with a confidence of
at least `--min-confidence` (default 0.8). A violation refuses it, and so does a verdict that isn't
conclusive: `unknown`, `not_applicable` (no code the rule applies to was found), or one below the
threshold, such as a violation reported at 0.55. Models can be wrong about facts outside the code,
like whether a URL resolves, and a low confidence is the sign. A verdict that comes without an
explanation, a confidence or evidence is no judgement and is refused as such. The Claude provider
never caches an empty answer. In an audit in parts it asks again for that rule once, and otherwise
leaves the rule `unknown` with an RE002; in an audit that fits one request, an empty detail is
reported as an RE002 and the verdict stands, without its reasons. The refusal lists the verify run's diagnostics, such as RE002 for a request that failed. When verification can't run (no
`.strspc/config.yaml`, no AI provider, provider unavailable, or the rule isn't in the configured
sources) the promotion is refused with verify's exit code. So is a rule whose copy under `--dir`
differs from the one in the configured sources, since the verdict wouldn't be about it. `--skip-verify` promotes without
verifying, for a rule a person has checked or a project without an AI provider. Draft → Published
is never verified.

**The verify record.** A promotion to Implemented writes `.strspc/verified/<RULE-ID>.json` in
`--project`, to commit with the change to `rules/`, so the pull request carries what the promotion
rested on: the rule's revision and a hash of its text, the files read (scope, count and a hash of
their content), the provider, model, effort and audit prompt, the threshold, and the verdict with
its explanation, confidence and evidence. A promotion with `--skip-verify` is recorded as skipped,
with no verdict. A project without `.strspc/` gets no record. If the rule is promoted but its
record can't be written, the command fails with exit 1 and says so; the rule stays promoted.

The files read stand for the whole code: `--path` and `--exclude` narrow what counts as existing.
Excluding tests (`--exclude '**/*_test.go'`) is fine for a rule about production code, but makes a rule
such as "every command has a test" fail.

A tree too large for one request is read in parts that collect what each file holds for each rule;
every rule is then judged on all of it, so a rule spanning files is judged on the whole tree. What
each file holds is kept in `.strspc/cache.db` (`--no-cache` skips it), so a rerun reads only the
files that changed. An audit that fits one request isn't cached.

As with `strspc check`, the rule files under `rules/` and `.strspc/config.yaml` are read like any
other file (SPCFGSRC-004), so a rule about rule files can be verified. The files holding the rules
being verified are left out: a rule's body and Notes quote what it forbids, and an audit reads a file
as code, so the rule's own file could count as violating it. Never read, even when `--path` matches
them: the tool state strspc writes under `.strspc/`, the records of earlier verdicts under
`.strspc/verified/` and the evaluation cache (`cache/`, `cache.db` and its `.recover.lock` and
`.recover.tmp`), and `.beads/issues.jsonl`, the beads tracker's export. Those are tool state that can
be out of date, not project content. Every other file under `.strspc/`, such as its `.gitignore`, and
the rest of `.beads/`, such as its git hooks, is read. Untracked, deleted, symlinked and binary files aren't
read either; the report lists those it skipped. A file counts as binary, as for `strspc check`, only when it
isn't valid UTF-8 and has a NUL byte in its first 8000 bytes. Any other file is read, with each NUL byte shown
as `\0` and each byte that isn't UTF-8 as `\xNN`, its lines numbered as in the file. Tracked in
[#291](https://github.com/SteerSpec/strspc-CLI/issues/291).

**Sub-entities.** Rule commands accept a sub-entity EUID anywhere a top-level EUID is accepted: the
CLI scans `sub_entities[]` of every entity file under `--dir` and refreshes the parent hash.

**Symbolic links.** Commands never write through an entity file that is a symbolic link, since its
target may lie outside `--dir`: rule, note and entity commands refuse it, and `entity rehash --all`
and `realm rewrite-added-by` list it as skipped. Edit the target where it lives. Commands that only
read, such as `entity standards list`, follow the link.

**Superseding.** Rules that have left Draft are immutable, so `rule supersede` creates a Draft that
replaces them. It leaves the original unchanged: when the new rule reaches Implemented, the old one
must be Retired, or Terminated if it never left Published; otherwise `strspc diff` warns (`RD006`), and
`--strict` makes that an error. `rule retire` moves an Implemented rule to Retired. `rule terminate`
moves a Published rule, never in force, to Terminated, in or after the change in which its successor
enters Published (RULST-012); it's refused while no successor is Published or later. A rule that's
already Retired needs nothing; `rule terminate` (or `rule retire`, kept for compatibility) moves it
on to Terminated. In a Standard Realm, whose rules never become Implemented (STDRLM-010), `rule
terminate` moves a Published rule to Terminated with no successor, and `strspc diff` accepts it, as
strspc-manager's `CompareDir` does, when the entity file sits in the Standard Realm's own directory.

**Notes.** Types are `rationale`, `example`, `counter_example`, `reference`, `applies_to`, `changelog`,
`clarification`, `deprecation_notice`, `supersedes`, `extends`, `related`, `standard` and `structured`. A
note can be revised but never removed. `changelog`, `supersedes`, `extends` and `related` notes can't change
once added. A rule has at most one `applies_to` note (NTE-047, RL052), and it is frozen once the rule
leaves Draft (NTE-048): `diff` reports a change to it as RD036. `note add` and `note update` refuse
a second `applies_to` note, and any add, edit or retype of one once the rule has left Draft. A note
or Realm Note of a type other than `structured` must hold no more than 800 Unicode code points after a
change that adds it or changes its content or type (NTE-050): `diff` reports a longer one as RD038, an
error.

A `standard` note maps its rule to one clause of a declared standard (`<standard-id>:<clause>`). It can be
added, revised, or retyped to `reference` and back in any rule state, without changing the rule's revision
(NTE-017, NTE-018); retyping it to `reference` is how a mapping is withdrawn (NTE-019).

A `structured` note holds the machine-readable form of its rule, as `<format>:<payload>` with neither
part blank (NTE-037), such as `json:{"max_retries": 3}`. SteerSpec doesn't interpret the payload
(NTE-039). A rule holds at most one (NTE-040), and it is frozen once the rule leaves Draft: it can't be
added, revised or retyped after that (NTE-041, which `strspc check` reports in a diff as RD025).

```bash
strspc note add CFG-001 --type structured --body 'json:{"max_retries": 3}' --added-by github:alice
```

Each of these two types needs a core pin whose entity schema accepts it: `standard` needs
`dev.steerspec.core` 1.15.0 or later, and `structured` 1.23.0 or later. Under an older pin, `note add` and
`note update` refuse to write a note of that type, whether it is new, retyped or only revised, and say
how to upgrade the pin.

**Contributors.** `--added-by` takes a contributor identifier, `<idp>:<login>` with `github` as the
only provider (CTRB-001, CTRB-002). When the Realm lists `realm.contributors`, the value must name
one of them (CTRB-005), and a sub-realm uses its parent's list (CTRB-006). An `@handle` or an email
address is refused; `realm rewrite-added-by` migrates files that still hold them, and `strspc lint`
reports any left (`RL032`, an error). `strspc diff` fails on a new rule or note by someone the Realm
doesn't list (`RD023`, an error). The list it checks against is the base's, so a change that adds
its own author to `contributors`, or removes the list, doesn't let its new entries through: add a
contributor in a change of its own first. Only a new Realm with no base contributor list in its
ancestry is unchecked, for its new files: a new sub-realm, however deep, takes the base list of its
nearest ancestor the base holds, and a Realm moved to another directory keeps its own (by its ID).

Rules the base holds keep the list of the Realm they come from, wherever in the repository that is,
even when only part of it is diffed. A moved entity is found by its ID where the base held it and
the change no longer does, so another Realm's entity of the same ID, left in place, isn't taken for
its origin, and a file edited where it is is never a move. A rule moved within its Realm keeps that
Realm's list alone, even if another Realm deletes an entity of the same ID. Moved into another
Realm, they are checked against both Realms' base lists, so a move between Realms that list no one
in common fails `RD023`. A move from a Realm with a list into one that is new or has no list at the
base is refused, as is a change that renames a Realm's ID and edits its rules: structural changes
and content edits go in separate changes, the structural one first. Between Realms that list no
one, themselves or through an ancestor, rules move freely. A `realm.json` the base holds as a link
fails a diff that compares its Realm, a parent of it or a Realm below it, and a rule moved from
under it; one elsewhere in the repository doesn't. Here `strspc diff` is stricter than
strspc-manager's `CompareDir`, which matches files by path, so a moved file is new to it and only
the Realm it lands in counts.

`realm contributor` edits the list, so realm.json is never edited by hand. A sub-realm's list is its
parent's, so it is edited there:

```bash
strspc realm contributor add github:alice --github-id 1234567 --email alice@example.com
strspc realm contributor list
strspc realm contributor remove github:alice
```

`--github-id` records the account's numeric ID, which survives a rename (CTRB-008):
`gh api users/<login> --jq .id` prints it. `add` needs `dev.steerspec.core` 1.16.0 or later.

Without `--added-by`, `rule add`, `note add` and `rule supersede` use `$STRSPC_ADDED_BY`, then the
listed contributor whose email is your `git config user.email`, and print which one they used. The
value is checked like the flag's, before anything is written.

`realm rewrite-added-by` migrates existing values, with a patch bump for each changed entity file. It
also rewrites the authors of the Realm Notes in the `realm.json` of `--dir` and of its sub-realms, so
renaming a contributor updates them too; a changed manifest keeps its version and gets its hash
recomputed, if it has one. A sub-realm directory that is a symbolic link is listed and not followed.
An `override_ack` note never changes once added, `added_by` included (NTE-044): the command leaves it
as it is and lists it as kept (`kept` in `--json`), and a file whose only matches are such notes isn't
touched. `strspc diff` reports any change to an existing `override_ack` note as `RD033`, an error.

A value that isn't a contributor identifier, such as an `@handle` or an email address, migrates to any
identifier. An identifier changes only to another identifier of the same contributor (CTRB-011): the
same GitHub login in another case, or a login that an entry of the Realm's contributors with the same
`github_id` names. The command checks this against the contributors listed before the rewrite, a
sub-realm against its parent's, and refuses any other change before writing anything: a refusal
anywhere in the tree leaves every file as it was. `strspc diff` reports one
that got through as `RD037`, an error. To follow a GitHub rename, list the new login with the old
one's `github_id`, then rewrite. These are two changes, and the first must merge before the second:
`strspc diff` checks a renamed `added_by` against the contributors of the base, so the rewrite is
refused while the new entry isn't merged yet. `rewrite-added-by` warns when the Realm's contributors
differ from the committed ones.

```bash
strspc realm contributor add github:alice-gh --github-id 1234567   # the old login's github_id
# merge that change, then:
strspc realm rewrite-added-by --map github:alice=github:alice-gh
```

For example:

```bash
strspc realm rewrite-added-by --github-handles --dry-run         # preview @alice → github:alice
strspc realm rewrite-added-by --github-handles --map alice@example.com=github:alice
```

**Inheritance.** An entity can inherit another entity's rule set, in the same Realm or in a declared
dependency, and a rule can override one inherited rule for that entity:

```bash
strspc realm add SAVACCT --title "Savings Account" --inherits dev.globalbank.core:ACCT
strspc rule add SAVACCT --body "Withdrawals MUST be capped." --added-by github:alice \
  --overrides dev.globalbank.core:ACCT-005 # strspc-refs: ignore
```

`entity add` also takes `--inherits`, and `rule supersede` takes `--overrides` to keep an override in
force on the replacement rule.

An override replaces the inherited rule only once it is Published or Implemented. While it is a Draft,
the inherited rule stays in force. `check` and `rule verify` then ask the AI provider whether the two
rules conflict, and report a conflict as an RE007 warning. To publish an override, a contributor first
acknowledges it with an `override_ack` note whose body is the rule's current revision (RUL-022). That
needs core 1.26.0 or later:

```bash
strspc note add SAVACCT-001 --type override_ack --body 0 --added-by github:alice # strspc-refs: ignore
strspc rule promote SAVACCT-001
```

## Realms and dependencies

`strspc realm init` creates `realm.json` and vendors the schemas in `_schema/`
([SPEC §2.8](https://github.com/SteerSpec/strspc-manager/blob/v1.47.1/docs/SPEC.md#28-realm)). A realm
other than `dev.steerspec.core` and its sub-realms must depend on `dev.steerspec.core` (RLM-031), so
`realm init` declares that dependency at the release it vendors the schemas from. It writes the same
entry as `--dependency dev.steerspec.core@X.Y.Z=github://SteerSpec/strspc-rules@vX.Y.Z/rules/core`
would, and its output names the release. A `--dependency` that names `dev.steerspec.core` is used instead.
`realm add-subrealm` declares none: a sub-realm inherits its parent's (RLM-014).

The schemas are copied unchanged from the `dev.steerspec.core` release tag in `strspc-rules`: the
`--core-version` you pass, else the core dependency's version, else the latest release. Since core
release 1.20.0 each file carries its release as a top-level `x-steerspec-core-version`. Copies of
older releases have no such field. `realm init` refuses a core dependency whose `github://` source tag
differs from its version, and a `--core-version` that differs from the dependency.

`realm init` keeps the schemas it copies in the [schema cache](reference.md#schema-cache), by
release, and reads them from there when they are cached, so a pinned release needs no network the
second time. When the latest release can't be looked up, such as offline or when rate limited, it
uses the newest release whose schemas are all cached, and prints a warning naming it and why the
lookup failed. With none cached, it fails and asks for `--core-version`.

```bash
strspc realm dep add com.acme.shared@1.0.0=../shared
strspc realm dep list
strspc realm dep remove com.acme.shared
strspc realm add-subrealm --parent-dir rules --dir rules/sync --id com.acme.app.sync --title "Sync"
```

`realm dep remove dev.steerspec.core` is refused for a top-level realm, which `realm validate` would
then fail with RM034. A sub-realm, and core itself, may drop it. To move a top-level realm to another
core release, use `strspc realm dep upgrade dev.steerspec.core --to <version>`. `upgrade` only moves a
`github://` source pinned to a release tag; for any other source, such as a local `../core`, replace
the entry in one write:

```bash
strspc realm dep add dev.steerspec.core@<version>=../core --replace --dir rules
```

`realm dep add` refuses a dependency the realm already declares unless you pass `--replace`, and
`--replace` needs one to replace.

**Where a local source may point.** A local `source` is a path relative to the realm that declares
it, written with `/`, such as `../shared`.
- It must resolve, with its links followed, inside the innermost git repository that holds the
  declaring realm. Outside any repository it must resolve inside the project: the directory `check`
  runs in for `check` and the commands built on it, and the realm's own directory for the other
  commands.
- A realm inside a submodule or another nested repository can therefore depend only on realms in
  that repository. It can't use a sibling in the outer repository: give that dependency a
  `github://` source instead.
- The same applies to a sub-realm's directory, and to a local rule source in
  `.strspc/config.yaml`, which must resolve inside the repository that holds the project.
- On Windows, a link or junction on the way is refused.
- Commands that read the realm refuse a source that doesn't meet this, and the error names the
  source.

A sub-realm inherits its parent's dependencies unless you pass `--no-inherit-deps`. `add-subrealm`
doesn't declare it in the parent: add the directory name to `sub_realms` in the parent's `realm.json`,
or `realm validate --recursive` skips it.

`add-subrealm` copies the schemas from the parent's `_schema/`. It fetches any that are missing from
the core release the parent pins, through the schema cache as `realm init` does. When the parent
pins no release and the latest can't be looked up, it uses the newest release cached in full and
prints the same warning.

**Keep dependencies current.** Dependabot and Renovate can't read `realm.json`, so a pinned dependency
drifts silently. `strspc realm dep upgrade` moves each `github://` dependency pinned to a release tag
to the latest release of its repository, rewrites `version` and the `@vX.Y.Z` in `source`, then
validates the realm (strict, recursive).

```bash
strspc realm dep upgrade --check    # exit 1 if an upgrade is available; writes nothing
strspc realm dep upgrade            # upgrade every dependency
strspc realm dep upgrade dev.steerspec.core --to X.Y.Z
```

When `dev.steerspec.core` is upgraded, the `_schema/*.json` files that differ from the new release's
copies are replaced by them, so the realm doesn't trip RM015 (schema drift). This covers sub-realms
that inherit the pin; one that pins its own core is left alone. Files the core release doesn't hold
are left alone too. If the new version breaks the realm, `realm.json` and the schema files are
restored and the command exits non-zero.
The repository's `.strspc/config.yaml`, when there is one, gets the same pin change. It is validated
against `config.v1` first, as every command that reads it does: a config that doesn't match, or no
schema to check it against, stops the upgrade before any file is written.
Dependencies are never downgraded. Sources that aren't `github://` references, and those on `@latest`,
a branch or a commit SHA, are skipped. See [GitHub sources](reference.md#github-sources) for private
repositories.

**Manifest hash.** Since core 1.21.0, `realm.json` may carry a `hash`: the Blake3 hash of the manifest
without that field (RLMMNFST-013, a Draft rule), which `realm validate` checks (RM025). Every `realm`
command that rewrites a manifest with a hash recomputes it (RLMMNFST-014). `realm init` writes none.
After editing `realm.json` by hand or by a script, such as a release bump or a pin change,
`strspc realm rehash` adds the hash or refreshes it, in the realm and each sub-realm it lists. Adding
one needs a `dev.steerspec.core` pin of 1.21.0 or later.

```bash
strspc realm rehash                 # add or refresh the hash of ./rules/realm.json and its sub-realms
strspc realm rehash --json
```

## Author a Standard Realm

A Standard Realm transcribes an external standard, such as OWASP ASVS 5.0.0, so that projects can
measure their coverage of it ([Against a linked Standard Realm](standards.md#against-a-linked-standard-realm)).
Its rules are the standard's text, and each carries the `clause` it transcribes. The rules defining it
(STDRLM, RUL-015 to RUL-017, RLMMNFST-008 to RLMMNFST-011) are Draft in `dev.steerspec.core`, and a
Standard Realm needs core 1.21.0 or later.

`realm init --kind standard` writes the manifest. A Standard Realm needs the `--edition` it
transcribes (STDRLM-002), the SPDX `--license` of the text (STDRLM-003) and an attribution,
`--attribution-text` with `--attribution-url` (STDRLM-015). `--profiles` lists, in order, the profiles
its rules may declare, such as the standard's levels (STDRLM-004). A code Realm may have a license and
an attribution too. `--edition` and `--profiles` are refused without `--kind standard`. Add the
`--dependency` on `dev.steerspec.core` as in the [quick start](../README.md#quick-start).

```bash
strspc realm init --dir rules --id dev.steerspec.std.owasp.asvs.v5 --title "OWASP ASVS" \
  --kind standard --edition 5.0.0 --profiles L1,L2,L3 --license CC-BY-SA-4.0 \
  --attribution-text "OWASP ASVS 5.0.0, by the OWASP Foundation" --attribution-url https://owasp.org/
strspc realm add V01 --title "Chapter V1"
strspc entity add V01S01 --parent V01 --title "Section V1.1"
strspc rule add V01S01 --clause V1.1.1 --profiles L2,L3 --body "<the requirement's text>" --added-by github:alice
```

`rule add --clause --profiles` sets the rule's `clause` (RUL-015) and `profiles` (RUL-016). The Realm
is the one whose `realm.json` is nearest above the entity file, so a sub-realm's own. In a Standard
Realm every new rule needs a clause (STDRLM-005), and profiles when the Realm declares any
(STDRLM-018). Each profile must be one the Realm declares (STDRLM-008), and the rules of one clause in
an entity declare the same profiles (STDRLM-009), so a clause written as several sentences is several
rules with one clause and one set of profiles. Outside a Standard Realm both flags are refused
(RUL-017). Each refusal cites the rule it enforces.

In a Standard Realm, `rule supersede` supersedes only a Published rule (STDRLM-017), and the new rule
keeps the clause and profiles of the rule it supersedes (STDRLM-012). Elsewhere the new rule has
neither (RUL-017), so superseding a code Realm's rule that carries them drops them from the new rule.
`rule show` prints both. A Standard Realm's rules are Published once the transcription is checked,
and never Implemented (STDRLM-010): `rule promote` refuses Published → Implemented there, without
verifying. Promoting such a fix to Published terminates the rule it supersedes in the same change
(STDRLM-013), as `diff` expects (RD030). The clause and profiles of an existing Draft rule can't be changed: abandon
it and add another. A Standard Realm's rule declares no overrides (STDRLM-022): `rule add` and `rule supersede`
refuse `--overrides` there, and `lint` reports a rule that has one as RL047, unless the rule is Abandoned,
Retired or Terminated.

`check` and `rule verify` never send a Standard Realm's rules to the AI provider (STDRLM-011), whether
the Realm is a configured rule source or a dependency. Each skip is reported: as warning `RE005`, or as
error `RE006` when skipping would switch off enforcement, for a rule that is Implemented, in both
`evaluate_on` and `fail_on`, has `overrides` or is live without a `clause`. `rule verify` judges the
rules it's given whatever their state, so naming a Standard Realm rule makes it exit 1 with `RE006`: a
transcribed standard is measured with `strspc standards`, not audited.
