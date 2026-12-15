# Render rules and run in CI

Back to the [README](../README.md).

## Show rules

`strspc rule show` prints rules looked up by ID or by entity, with their state, body and notes, so a
prompt or a doc can name a rule instead of copying it. Like `refs`, it reads `.strspc/config.yaml` in
the current directory and includes the realm dependencies it pins:

```bash
strspc rule show CMD-001                      # one rule
strspc rule show CFG --state I,P              # an entity's own rules, narrowed by state
strspc rule show dev.steerspec.core:ENT-001   # only in that realm
strspc rule show CMD-001 CFG --json           # a JSON list
```

An unqualified ID resolves to the first source that holds it, the way `refs` resolves citations.
A rule ID may also be written the way its realm's `rule_identifier_format` renders it, when that
changes its shape: `CMD_001` for `id_splitter: "_"`, or `001-CMD` for `euid_position: closing`.
`--state` narrows what an EUID selects; a rule named by its ID is shown whatever its state. A
sub-entity is selected by its own EUID. If any argument matches nothing, nothing is printed and the
command exits 1; a configuration or resolution error exits 2, and `--json` output that can't be
written exits 4.

## Rule history

`strspc history` lists the changes to the rules of an entity, derived from the git history of its
file: one row per change to a rule, oldest first, with the rule set version the commit produced and
the pull request named in its subject. Dates are commit dates in UTC. `strspc rule history` does the
same for one rule:

```bash
strspc history CMD                          # every change to CMD and its sub-entities
strspc history CMD --rule CMD-001 --json    # one rule, as JSON
strspc rule history CMD-001                 # the same, plus the addition of a rule superseding it
strspc history CFG --since 0.2.0            # changes that produced a version above 0.2.0
strspc history CFG --between 0.1.0..0.3.0   # above 0.1.0 and up to 0.3.0; either side may be empty
```

A change is `added`, `body_changed`, `promoted`, `retired`, `terminated`, `abandoned`,
`state_changed` (a move the lifecycle doesn't name), `metadata_changed`, `superseded` or `removed`.
A removed rule carries the version before the commit. Renames of the file are followed, a merge that
only brings in a change made elsewhere isn't listed again, and uncommitted changes aren't shown.
A sub-entity EUID shows that sub-entity's changes only.

History needs a full git checkout. A shallow clone (GitHub Actions: check out with `fetch-depth: 0`),
a realm downloaded into `.strspc/cache/` and a file never committed are errors that exit 2. An
unknown entity or a malformed rule ID exits 1, and `--json` output that can't be written exits 4.

## Render rules

```bash
strspc render rules/CFG.json                        # single file to stdout
strspc render rules/ -o docs/                       # directory to docs/ (default: alongside the source)
strspc render rules/CFG.json --json                 # normalized JSON for tooling pipelines
strspc render rules/CFG.json --template my.md.tmpl  # custom Go template
```

Rule identifiers follow the `rule_identifier_format` of the realm that owns the entity file (the
nearest `realm.json`; for a sub-realm, its parent's format). Without one, the RLIFRMT defaults apply,
as in `[ENT-001.0/D]`. Only the rendered form changes, never the stored ID
([SPEC §4](https://github.com/SteerSpec/strspc-manager/blob/v1.47.1/docs/SPEC.md#4-rule-identifier-format)).

An entity that declares `inherits` gets an "Inherited rules" section listing the rules it inherits,
with their owner and state, and which of its own rules overrides them. `--json` adds them as an
`inherited` array, each entry naming the inheriting entity in `inherited_by`, also for sub-entities;
the array is empty when the chain resolved but nothing is inherited yet, and absent without a chain.
Only such a file makes `render` run realm-resolve, which can download `github://` dependencies into
`.strspc/cache/`. A chain that doesn't resolve is a warning and the entity renders without the section;
`strspc check` is what fails on it.

## Continuous integration

`strspc ci init` writes the workflow for the repository it runs in:

```bash
strspc ci init            # realm repo → lint workflow; other repos → check workflow + config
strspc ci init --dry-run  # print the files instead of writing them
```

- **Realm repo** (has `rules/realm.json`): `.github/workflows/strspc-lint.yml` validates the realm,
  lints entities and checks lifecycle transitions on pull requests, in strict mode.
- **Consumer repo**: `.strspc/config.yaml` plus `.github/workflows/strspc-check.yml`. Without the
  provider's API key secret (`ANTHROPIC_API_KEY` for `claude`) the job runs structural checks only.
  `--provider openai` (experimental) names openai in the config and passes `OPENAI_API_KEY`.
  SteerSpec/.github's `strspc-check.yml` accepts that secret from v1.9.0, which the default
  `--workflow-ref v1` follows. `ci init` warns for a `--workflow-ref` that is an older release tag
  (`v1.8.0`, `v1.8`); a branch or a commit SHA isn't checked.
- **Gated consumer** (`--gated`): in a repository the [trusted gate](#trusted-gate) covers, the gate's
  check job evaluates each pull request with the key. `--gated` writes a check workflow that passes no
  key, so a change is evaluated, and billed, once; the workflow says so in place of the key.
  `ci update` keeps it keyless, `doctor` reports it as intended, and `ci gate` notes a check caller
  that still passes a key.
- Both workflows run on `pull_request`, from the pull request's own head, so the pull request they gate
  can change or delete them. Their header says so, and how to make them a gate: require
  SteerSpec/.github's `strspc-required.yml` in an organization ruleset (see
  [Trusted gate](#trusted-gate)), or else protect them with `protected-paths` in
  SteerSpec/strspc-pr-review or code-owner review of `.github/`.
- When the repository already runs SteerSpec/strspc-pr-review, `ci init` prints a hint after writing
  to add `.github/workflows/**` to its `protected-paths`: the workflows run from the pull request's head.
- Workflows run for the repository's default branch (from `origin/HEAD`, else `main`); pass `--branch`
  to override, or `--kind realm|consumer` to override the detection.
- `--rules-source` points a consumer at your realm. If it's a private GitHub repository, add a
  `STRSPC_GITHUB_TOKEN` repository secret with read access to it.
- Without `--cli-version`, the workflows install the release the `STRSPC_CLI_VERSION` repository or
  organization variable names, and the latest `strspc` when it is unset (SteerSpec/.github v1.10.0 and
  later). Pass `--cli-version X.Y.Z` to pin one, and `--workflow-ref` to pin another ref of
  `SteerSpec/.github`.
- If a file exists, including a config from `strspc init`, the command exits 1, also with `--dry-run`.
  `--force` regenerates every file from the flags given, so repeat any pins and re-add any rule
  sources you added by hand. A check workflow `--gated` wrote stays keyless under `--force`, flag or
  not, and `ci init` says so; pass `--gated=false` with `--force` to put the key back.

`strspc ci update` brings the workflows `ci init` wrote up to date, so a template change such as the
pull request notice reaches a repository without repeating its flags:

```bash
strspc ci update                       # rewrite each from the current template, keeping its inputs
strspc ci update --dry-run             # print the changes, write nothing
strspc ci update --check               # exit 1 when a workflow is out of date; writes nothing
strspc ci update --cli-version 1.48.0  # also move the pin (or latest)
```

- It reads `.github/workflows/strspc-lint.yml`, `strspc-check.yml` and `strspc-deps-bump.yml`, and
  keeps each one's workflow ref, `cli-version` pin, realm path and branch. `--cli-version`,
  `--rules-path` and `--workflow-ref` replace the input they name. It never touches
  `.strspc/config.yaml` or any other workflow.
- It keeps exactly the secrets each workflow passes, so a workflow never gets a secret it didn't
  have, whatever ref it calls. When the current template passes one more, such as
  `STRSPC_GITHUB_TOKEN`, which the first check template lacked, it leaves that file alone and names
  `ci init --force`.
- A file is rewritten only when all it holds is what an earlier `ci init` wrote for those inputs:
  the same settings, and no comment of your own. One that holds anything else, such as an input,
  job key or comment added by hand, is never overwritten. `ci update` prints how it differs from
  what `ci init` writes and exits 1; `ci init --force` replaces it.
- `strspc doctor` names `ci update` when a generated workflow is out of date.
- A workflow from an earlier `ci init`, whose notice doesn't name `strspc-required.yml`, is still one
  `ci update` rewrites: the old notice isn't a comment of your own.

### Trusted gate

The callers above run from the pull request's head. For a gate the pull request can't change, an
organization ruleset requires SteerSpec/.github's `strspc-required.yml` at `refs/tags/v1`, and each
repository configures it with `STRSPC_*` repository variables. Their list and defaults are in the
[Trusted strspc gate](https://github.com/SteerSpec/.github#trusted-strspc-gate) section of that
repository's README. `strspc ci gate` derives them from the repository:

```bash
strspc ci gate                         # print the variables and the gh variable set commands; writes nothing
strspc ci gate --check                 # exit 1 when a variable doesn't match or contradicts the repository
strspc ci gate --apply                 # set those that differ through the GitHub API, printing old → new
strspc ci gate --repo acme/specs       # another repository than origin's
strspc ci gate --apply --release-branch develop  # also set STRSPC_RELEASE_BRANCH, once rules cover develop
```

- A realm under the rules path keeps `STRSPC_LINT` on and sets `STRSPC_RULES_PATH`, and the core realm
  sets `STRSPC_CORE`. Without a realm, `STRSPC_LINT=false`; without `.strspc/config.yaml`,
  `STRSPC_CHECK=false`, since each job fails without what it checks.
- The `strspc-lint` and `strspc-check` callers' inputs, hand-written callers included, give
  `STRSPC_REFS`, `STRSPC_REFS_ALLOW_STATE` (`none` for an empty `refs-allow-state`),
  `STRSPC_REFS_EXCLUDE`, `STRSPC_REQUIRE_EVALUATOR` and `STRSPC_CLI_VERSION`. Callers that pin
  different releases are refused: pin one with `ci update --cli-version`.
- A variable no caller decides, such as `STRSPC_CLI_VERSION` when no caller pins a release, is kept
  as an admin set it: `--check` doesn't compare it and `--apply` doesn't touch it. The variables are
  the admins', the workflows a pull request's.
- `STRSPC_RELEASE_BRANCH` skips the lifecycle diff on pull requests from that branch into `main`, so
  it is never derived. When `develop` and `main` exist (on `origin`, or through GitHub for `--check`
  and `--apply`), `ci gate` suggests it and prints no command for it. `--release-branch <name>` opts
  in: `--apply` then sets it only after GitHub's branch rules API shows a `pull_request` rule on that
  branch, and exits 2 when none does, the branch doesn't exist, or the API can't tell. `--apply`
  never deletes it, and without the flag never writes it. `--check` exits 1 when it names a branch
  that doesn't exist or that no `pull_request` rule covers.
- A value read from a workflow is set only when it is one `strspc-required.yml` accepts: a release
  version, a relative path with no `..`, `true` or `false`, rule states, or globs.
- `--apply` deletes a variable whose default is wanted, and leaves alone one that already has the
  wanted effect. It refuses to turn every job off, for a repository with neither a realm nor a
  config. `--check` also reports `STRSPC_LINT=false` in a realm repository,
  `STRSPC_RELEASE_BRANCH` naming a branch that doesn't exist, and a gate that checks nothing.
- A `strspc-check.yml` caller that passes an API key, while the gate's check job runs (the repository
  has `.strspc/config.yaml`), is a contradiction: the gate evaluates the same pull request, so each
  change is evaluated, and billed, twice. `--check` exits 1 on it and the default mode prints it.
  `--apply` sets the variables, prints it and exits 1. Fix it with
  `strspc ci init --kind consumer --gated --force`, or drop the key secret by hand.
- `--check` and `--apply` need `GITHUB_TOKEN` or `GH_TOKEN` with access to the repository's Actions
  variables; an owner other than SteerSpec must be listed in `STRSPC_TOKEN_OWNERS`. A failure to reach
  GitHub exits 2.
- The values come from the checkout's files, which a pull request can change: run `--apply` on the
  default branch, not on a pull request's head.
- Creating the organization ruleset is an org admin's step; `strspc ci gate` doesn't do it.

### Reusable workflows

The generated files call the reusable workflows in
[SteerSpec/.github](https://github.com/SteerSpec/.github), pinned to `@v1`:

```yaml
jobs:
  rules:
    uses: SteerSpec/.github/.github/workflows/strspc-lint.yml@v1
    with:
      path: rules/
  check:
    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@v1
    secrets:
      ANTHROPIC_API_KEY: ${{ secrets.ANTHROPIC_API_KEY }}
```

| Workflow | Runs | Notable inputs |
| -------- | ---- | -------------- |
| `strspc-lint.yml` | `realm validate`, `lint` and `diff`, and optionally `refs` | `diff: false` for release PRs that aggregate promotions; `core: true` for the core realm; `refs: true` to check rule citations, which needs `.strspc/config.yaml` and strspc 1.30.0 or later; `refs-allow-state` lists the rule states a citation may name, `D` by default and none when empty; `STRSPC_GITHUB_TOKEN` for private rule sources |
| `strspc-check.yml` | `check`, or `check --static-only` without a key | `cache: true` only where every rule source is public: the cache stores explanations that fork PRs can restore |
| `strspc-deps-bump.yml` | `realm dep upgrade`, then opens one pull request | Run it on a schedule; it never merges |

### What strspc reads

`strspc sources --local` lists every local path `check` (or `refs`, `--for refs`) reads to find its
rules, through the same resolution as those commands, with no network request:

```bash
strspc sources --local                        # JSON: {"for": "check", "paths": [...]}
strspc sources --local --format nul           # path, kind, origin, exists, each NUL-terminated
strspc sources --local --from ../base         # resolve against another tree, such as the PR's base
```

- Each entry has a `path` (relative to the root, absolute outside it), a `kind` (`config`, `cache`,
  `rule_source`, `realm_manifest`, `sub_realm`, `dependency`, `dependency_manifest`,
  `parent_manifest`, `link`, `link_target`, `remote`), the `origin` that declared it, and whether it
  `exists`. A directory entry covers everything under it.
- An entry with `exists: false` is a path `check` looks for and reads when it is there: a gate that
  restores the listed paths from the base deletes the pull request's copy of it.
- `dependency_manifest` is the `realm.json` of a local dependency, at any depth, that `check` reads
  before resolving to vet the dependency sources it declares, whether or not anything inherits from
  that dependency. Only the manifest is listed, not the dependency's directory, and it is listed with
  `exists: false` when absent.
- It lists `.strspc/config.yaml`, `.strspc/cache` (check reads cached github:// sources from it),
  `.strspc/cache.db` and the files its store makes next to it (for `check` only: the evaluation
  cache), each
  local rule source, the manifests of its realms and sub-realms, their local dependencies, the
  dependencies an `inherits` or `extends` note reaches, and the parent `realm.json` looked for above
  each realm, even when absent. `github://` sources and dependencies are listed as `remote`, never
  fetched.
- A link inside the root is listed with its target. It fails, printing nothing, on any resolution
  error: a missing source or dependency, a path or link leaving the root, a manifest with a key given
  twice or one that only matches case-insensitively (such as the Kelvin sign or the long s).
- The config and each manifest are validated offline against their schemas when those are cached
  (no request is made), and refused as `check` refuses them. When no schema is cached, that
  validation is skipped here; `check` validates them later.

A trusted CI gate can run it on a checkout of the base, restore each listed path from the base, and
fail when the pull request's own list differs.

### Manual steps

Outside those workflows, run the CLI through the [setup action](../README.md#installation):

```yaml
- uses: actions/checkout@v4
  with:
    fetch-depth: 0                     # --base needs the merge base
- uses: SteerSpec/strspc-CLI/.github/actions/setup-strspc@v1.36.0
- run: strspc lint rules/ --strict
- run: strspc diff rules/ --pr ${{ github.event.pull_request.number }}
  env:
    GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}
- run: strspc check --base origin/develop --format github
  env:
    ANTHROPIC_API_KEY: ${{ secrets.ANTHROPIC_API_KEY }}   # this step only
    GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}             # github:// rule sources
- name: Check that rendered Markdown has no drift
  run: |
    strspc render rules/core/ -o rules/core/ --format markdown
    git diff --exit-code rules/core/*.md
```
