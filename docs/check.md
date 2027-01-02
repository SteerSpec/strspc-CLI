# Check code changes

Back to the [README](../README.md).

`strspc check` resolves the configured rule sources, collects a unified diff, and asks the AI provider
for one verdict per rule: `compliant`, `violated` or `not_applicable`. Violations of rules in a
`fail_on` state fail the check; other violations are warnings.

```bash
strspc check                                 # working tree vs HEAD
strspc check --staged                        # index vs HEAD (pre-commit)
strspc check --base origin/develop           # merge base of origin/develop and HEAD vs working tree
strspc check --pr 42                         # same, with the PR base resolved through gh
strspc check --diff-file change.diff         # evaluate a diff produced elsewhere
strspc check --static-only                   # no AI call (RE003)
strspc check --format github                 # ::error/::warning annotations + $GITHUB_STEP_SUMMARY
```

| Flag | Description |
| ---- | ----------- |
| `--base <ref>` | Diff the working tree against the merge base of `<ref>` and HEAD |
| `--staged` | Diff the index against HEAD |
| `--pr <n>` | Diff against the base of GitHub PR `n` (needs the `gh` CLI) |
| `--diff-file <path>` | Read a unified diff from a file, with repository-relative paths as `git diff` prints them |
| `--format human\|json\|github` | Output style; `github` emits annotations and appends a table to `$GITHUB_STEP_SUMMARY` |
| `--provider`, `--model` | Override `evaluator.provider` and `evaluator.model` |
| `--effort low\|medium\|high\|xhigh\|max` | Override `evaluator.effort`. A provider without a reasoning-effort setting refuses it (exit 2). JSON output reports it as `effort` |
| `--endpoint <url>` | Provider endpoint; needed to opt in to a host the config may not set ([endpoint safety](#safety-and-configuration-checks)). `https://`, or `http://` to a loopback host |
| `--static-only` | Skip AI evaluation (also implied by `evaluator.provider: null` or `static-only`) |
| `--core-version <X.Y.Z\|latest>` | Use this `dev.steerspec.core` release for this run instead of the one the config pins ([try another core release](#try-another-core-release)) |
| `--no-cache` | Don't read or write `.strspc/cache.db` |
| `--verbose` | Print resolution, diff, cache and token-usage details to stderr |

Diff selection precedence: `--diff-file` > `--staged` > `--pr` > `--base` > `$GITHUB_BASE_REF`
(`origin/<ref>`, fetched when missing) > working tree vs HEAD. A source of scope `global` governs
every file of the project (SPCFGSRC-004), so the rule files under `rules/` and `.strspc/config.yaml`
are evaluated like any other file. A rule the diff edits, its body or one of its Notes, goes with the
diff as context, with its body and every Note as the diff leaves them, and is not judged itself; for
`--staged` that is the staged content, otherwise the working tree. A `--diff-file` can come from any
pair of commits, whose head side isn't known, so its edited rules go without context. Never
evaluated: the tool state strspc writes under `.strspc/`, the records of earlier verdicts under
`.strspc/verified/` and the evaluation cache (`cache/`, `cache.db` and its `.recover.lock` and
`.recover.tmp`), and `.beads/issues.jsonl`, the beads tracker's export. Those are tool state, not
project content, and can be stale. Every other file under `.strspc/`, such as its `.gitignore`, is
evaluated. A file moved out of an excluded path shows as added, with its content. A changed file is
diffed as text, whatever `.gitattributes` says, unless it is binary: not valid UTF-8, with a NUL byte
in its first 8000 bytes. A binary file reaches the evaluator as "Binary files differ", and warning
`CHK004` names it; so does a file a `--diff-file` shows as binary. The warning doesn't change the exit
code. A `--static-only` run reads no diff and gives none. Whatever the diff's source, each NUL byte
in the lines sent shows as `\0` and each byte that isn't UTF-8 as `\xNN`; a diff with neither is sent
unchanged. File names in the header lines are sent as git wrote them, and git quotes non-ASCII names
unless `core.quotePath` is off. The check only
writes inside `.strspc/` (`cache/`, `cache.db`).

| Exit code | Meaning |
| --------- | ------- |
| `0` | No violation of a rule in a `fail_on` state (warnings may have been reported) |
| `1` | At least one rule in a `fail_on` state was violated, or got no result from the provider (SPCFGFAIL-003) |
| `2` | Configuration (empty `rules:`, unknown state code or provider, unsafe endpoint, a `fail_on` without an evaluator, a `--core-version` refused), rule resolution or diff collection failed |
| `3` | AI provider unavailable: no `ANTHROPIC_API_KEY` or `OPENAI_API_KEY` for the provider (or, with `evaluator.triage`, no `JEV_API_KEY` or `TYPESAFE_API_KEY`), rejected credentials (401/403), unreachable endpoint, or every request failed (a key without workspace scope, a rejected schema) |

## Try another core release

`--core-version` runs the check against another `dev.steerspec.core` release without editing the
config, for example to see what a pin bump would report before making it:

```bash
strspc check --static-only --core-version 1.25.0
strspc check --core-version latest
```

It takes a release version, `X.Y.Z` or `vX.Y.Z`, as `realm init --core-version` does, or `latest`,
which is looked up in SteerSpec/strspc-rules' releases when the run starts. A branch, a commit or a
prerelease is refused with exit 2, as rule-diff refuses a changed github source that doesn't pin a
release (RD031); so is `latest` when the lookup fails.

For that run only, it moves the ref of every `github://SteerSpec/strspc-rules@<ref>/rules/core`
source in `.strspc/config.yaml`, and of the `dev.steerspec.core` dependency of each source realm whose
`realm.json` pins it from GitHub, so the rules reached through the realm come from the same release. It
writes neither file. Schemas still follow each `realm.json` pin. A config with no `github://` core
source, or whose core is a local directory, has no release to swap: the check exits 2.

The summary names the release used and the one pinned (`core v1.25.0 (--core-version; the config pins
v1.20.0)`), `--verbose` says so on stderr, and `--format json` adds `core_version` and `core_pinned`.
Without the flag, the JSON has neither key. `strspc refs`, `strspc lint` and `strspc realm validate`
take the same flag ([Validate rule citations](validate.md#validate-rule-citations),
[Schemas](validate.md#validate-rules)). `strspc diff` doesn't: it compares the files of two refs and
reads no core release on either side.

## How evaluation works

The flow follows
[SPEC §8.3](https://github.com/SteerSpec/strspc-manager/blob/v1.47.1/docs/SPEC.md#83-evaluation-flow):

1. Resolve the rule sources and collect the rules in `evaluate_on` states. The rules of a Standard Realm
   are never evaluated (STDRLM-011): `RE005` reports them, or `RE006`, which blocks, when skipping one
   would switch off enforcement ([Author a Standard Realm](author-rules.md#author-a-standard-realm)).
   `rule_count` includes them and `standard_skipped` counts them.
2. Collect the diff. An empty diff ends evaluation with `RE004`.
3. Look each rule up in the cache, and send only the misses, one request per owning entity.
4. Get one verdict per rule, then re-read the diff for each violated rule to confirm it or withdraw it.
5. Report the results. A provider failure for a rule, or a response with no verdict for it, is
   `RE002`: an error for a rule in a `fail_on` state, which counts as violated and fails the check
   (SPCFGFAIL-003), and a warning for any other rule. That holds for every rule in a state of both `fail_on` and `evaluate_on`
   that was sent and got no verdict, whatever `RE002` says: the check reads which rules the provider
   judged, and raises the `RE002` of the rule and of its entity. A request the provider reports as
   partly failed (the diff or a hunk too large to send whole, a part of it left unanswered) may have
   judged its rules on part of the diff, so only its `violated` verdicts count: its other rules in a
   `fail_on` state fail the check, and none of its verdicts is cached. A rule the run never judged
   because it was cancelled or timed out is `RE008`, an error in a `fail_on` state and a warning
   otherwise (SPCFGFAIL-005).

Claude and OpenAI (experimental) are implemented. With provider `claude` or `openai` and no key
(`ANTHROPIC_API_KEY`, `OPENAI_API_KEY`) the check exits 3 rather than falling back, so pass
`--static-only` for structural checks. Cached verdicts expire after `cache.ttl`, and
changing a rule, its notes, the diff or the model invalidates them.

## Inheritance and references

An entity with `inherits` is evaluated on its effective rule set: the rules it inherits, minus those
replaced by its own rules in `evaluate_on`, plus its own, so `rule_count` includes inherited rules.
When the entity it inherits from is itself in a configured source, an inherited rule is evaluated once,
under its owner, and any violation is reported against the owner. The exception is an owner source
with `scope: local` whose directory doesn't hold the inheriting entity's source, or an inheriting
source with `scope: global`: the owner's rules don't see all of the inheriting entity's files, so the
inherited copy is evaluated too.
The check resolves the chain of every entity of a source that has a `realm.json`. These fail with
exit 2, also with `--static-only`:

| Code | Failure |
| ---- | ------- |
| `RR013` | An `inherits` target can't be resolved |
| `RR014` | An inheritance chain is cyclic or over 3 hops |
| `RR015` | An `overrides` target isn't a rule of an inherited entity |
| `RR017` | A `supersedes`, `extends` or `related` note of a live rule names a Realm that isn't declared |
| `RR018` | Such a note names a known Realm that holds no such rule |
| `RR028` | A Published or Implemented rule overrides a rule that is Draft in an inherited entity (RUL-028) |
| `RR029` | A rule overrides a rule of an inherited entity that itself declares `overrides` (RUL-026); `lint` reports the same within the scanned files as RL057 |
| `RR030` | A local dependency `source` names a directory outside its root: the innermost git repository holding the declaring realm, or, outside any repository, the project directory |

These are warnings:

| Code | Warning |
| ---- | ------- |
| `RR016` | An overridden rule isn't Published or Implemented, so the override has no effect. A Draft override of a Draft rule; a Published or Implemented one is `RR028` |
| `RR027` | A Published or Implemented override targets a rule an entity in between already overrides, so it replaces nothing (RUL-040) |
| `RR019` | A note or a rule body names a rule that isn't live: Abandoned, Retired, Terminated or superseded (RUL-032) |
| `RR020` | A rule body names a Realm that isn't declared |
| `RR021` | A rule body names a rule its Realm doesn't hold |
| `CHK003` | An entity declares `inherits` in a source without a `realm.json`, so its inherited rules aren't evaluated |

`strspc realm validate` doesn't run these checks. Rules named in an `extends` note are sent to the
evaluator with the rule that extends them, one hop only, so that rule is read in full; the verdict is
still for that rule alone.

## Safety and configuration checks

**Configuration.** Before it uses anything in `.strspc/config.yaml`, the check validates the file
against the published `config.v1` schema, kept in the [schema cache](reference.md#schema-cache). Each
mismatch is error `CHK002`, shown in every `--format`, and the check exits 2 before it looks at the
provider (exit 3). Examples are an unknown key, an empty `rules:` list, an empty file, and a state
name instead of its code: `fail_on: [implemented]` is refused, write `fail_on: [I]`. One schema
decides, and the config must match it:

- the latest `config.v1`, when it was just downloaded or its cached copy is less than an hour old;
- the `config.v1` of the newest core release in the cache, when no latest copy can be had;
- offline, with only an expired latest copy: that copy, unless the release copy is newer than the
  core release the expired copy names in `x-steerspec-core-version`. Then the release copy decides.

When neither schema is cached and the network can't be reached, the check exits 2 and asks you to run `strspc schema fetch`. A
latest copy that is there but isn't a usable schema also exits 2, without falling back to the release
copy: run `strspc schema clear`, then `strspc schema fetch`. A
config that passes the schema still exits 2 on an unknown `evaluator.provider`, on a `fail_on`
state that `evaluate_on` leaves out (SPCFG-013; D, P and I when it is absent, SPCFG-012), naming every such state, and on a `fail_on` that names a state in a config
with no evaluator: `evaluator.provider` null, absent or `static-only` (SPCFGFAIL-004, SPCFG-014). A
`provider` of `static` or the quoted string `"null"` exits 2 too: it is no provider strspc knows.
Both hold even with `--static-only` or without an API key: they judge the config, not the run.

Every command that uses the config validates it the same way first: `refs`, `rule show`,
`standards`, `rule verify`, `sync`, `status`, and `realm dep upgrade` before it rewrites the pins in
it. They stop with an error that lists the mismatches. `doctor` reports them as a failed
`config.schema` check and goes on. `schema fetch` reads the config without validating it, so that
it can fill an empty cache.

**Rule files.** Once the sources are resolved, and before anything is evaluated, the check validates
what it reads against the entity and realm schemas. That covers four things:

- every entity file of each source, and each `realm.json` that chose a schema: the nearest one above
  a file, listed as a sub-realm or not, and the ones it inherits a core pin from;
- the `realm.json` of each source realm and of its sub-realms;
- the whole tree of each realm a source or one of its sub-realms depends on, where a listed sub-realm
  without a readable `realm.json` is an error;
- the whole tree of each further dependency that an `inherits` or an `extends` note in those trees
  names.

The rules evaluated must then be the ones validated, source by source and realm by realm: if a file
changes during the run, the check exits 2 and asks you to run it again. To notice what a change left out as
well, the check resolves each source realm again, from the cache only: a change to what is inherited, or to whether a rule
named by an `extends` note is live (not Abandoned, Retired, Terminated or superseded), counts. It also exits 2 when one
source reaches two versions of a realm that differ in an entity it inherits or extends (or of which one
lacks it), or in whether a rule named by an `extends` note is live, in either direction: live in the version
the note's realm declares and not in the other, or the reverse. It can't then tell which was evaluated, so
it refuses on every run until the source uses one version, for instance after a rule is Terminated in a new
release that a dependency doesn't use yet. A reference qualified with a sub-realm counts against every
version of the realm that lists it, including one that doesn't list that sub-realm, but not against a
realm of that name declared by itself, which is compared only with its own versions. Two sources may use
different versions. A file with a key twice in one object, in any case, is
refused as well, as the schema and the parser would read it differently.

`strspc rule verify`, and so `strspc rule promote` to Implemented, run the same validation, and so do
`strspc refs`, `strspc rule show` and `strspc standards coverage` before they read the sources. Each realm
is checked against the schemas of the core release it pins, and core against its own release. A
sub-realm that pins none takes those of the realm that lists it, and a pin that isn't a release
selects the latest schemas. A file that doesn't match exits 2, naming the file and the first violations;
`strspc lint` lists them all. A schema that isn't in the [schema cache](reference.md#schema-cache)
and can't be fetched also exits 2: run the `strspc schema fetch` command the error gives, which names
the core release when there is one, once while online to check offline afterwards.

**Endpoint safety.** `.strspc/config.yaml` is repository content, so a pull request could point
`evaluator.endpoint` at a host that would receive your API key. The check accepts an endpoint from
the config only on the provider's own hosts:

| Provider | Config endpoint accepted |
| -------- | ------------------------ |
| `claude` | `https://` on `anthropic.com` or a subdomain |
| `openai` | `https://api.openai.com` |
| `openrouter` | `https://openrouter.ai` |
| `ollama` | A loopback host, `http://` too: it takes no key |

`claude` and `openai` (experimental) are available today; the others wait on
[strspc-manager#67](https://github.com/SteerSpec/strspc-manager/issues/67). Any other endpoint must
be opted in from outside the repository, with `STRSPC_EVALUATOR_ENDPOINT=<url>` (highest precedence) or
`--endpoint <url>`. Without that, it exits 2 with a message naming the host.
An opted-in endpoint must still be an `https://` URL, or `http://` to a loopback host (`localhost`,
`127.0.0.0/8` or `::1`), so the key never crosses the network in clear text. A plain-http endpoint
anywhere else exits 2.
