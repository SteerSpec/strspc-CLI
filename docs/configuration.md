# Configure and diagnose a project

Back to the [README](../README.md).

## Configure a project

`strspc init` writes `.strspc/config.yaml` and a `.strspc/.gitignore` that keeps `cache.db` and
`cache/` out of version control. Pass `--provider null` for an offline setup without an API key (its `fail_on` is left commented out, SPCFGFAIL-004), and
`--force` to overwrite. This example adds a local realm to the generated config
([SPEC §2.9](https://github.com/SteerSpec/strspc-manager/blob/v1.47.1/docs/SPEC.md#29-configuration)):

```yaml
rules:
  - source: github://SteerSpec/strspc-rules@v1.35.0/rules/core   # bumped per rules release
    scope: global
  - source: ./rules/
    scope: global
evaluator:
  provider: claude          # requires ANTHROPIC_API_KEY; static-only or a bare null skips AI evaluation
  model: claude-haiku-5-5   # the default
  effort: medium            # low | medium | high | xhigh | max
  # triage:                 # optional: Jev clears rules before the provider (JEV_API_KEY)
  #   provider: jev
  #   threshold: 0.05       # the default
cache:
  ttl: 24h
evaluate_on: [D, P, I]      # the default
fail_on:
  - I                       # state codes (D, A, P, I, R, T), not words
refs:
  coverage:                 # optional; see strspc refs
    - entities: [APP]
      files: ['.claude/agents/*.md']
```

| Field | Meaning |
| ----- | ------- |
| `rules[].source` | A local directory or a [`github://` reference](reference.md#github-sources). At least one is required (SPCFG-004). `check`, `refs`, `lint` and `realm validate` take `--core-version <X.Y.Z\|latest>` to use another core release for one run without editing this file ([Try another core release](check.md#try-another-core-release)). A local directory must not be a network or device path (`\\host\share`), nor, on Windows, reached through a symbolic link or junction; the same holds for the local `source` of a realm dependency |
| `rules[].scope` | `global` applies to the whole repository, `local` only to files under the source's own directory |
| `evaluator.provider` | `claude`, `openai` (experimental; needs `OPENAI_API_KEY`; `strspc init --provider openai` writes its default model), or `static-only` or a bare `null` (a YAML null, or no `provider`) for structural checks only (SPCFG-014). `static` and the quoted string `"null"` are refused (exit 2). On the command line, `--provider null` still means no evaluator, beside `--provider static-only`. `openrouter` and `ollama` are reserved and fail with a not-implemented error |
| `evaluator.endpoint` | Provider endpoint, subject to [endpoint safety](check.md#safety-and-configuration-checks) |
| `evaluator.model`, `evaluator.effort` | Model and reasoning effort passed to the provider |
| `evaluator.triage` | Optional: a cheap evaluator strspc-manager puts in front of the provider (SPCFGTRIAGE). It clears a rule it finds compliant or not applicable with a probability of violation under `threshold`; the others go to the provider. `provider` is required and must be `jev` (TypeSafe's Jev); `model` defaults to `jev-1.14.0`; `threshold` defaults to 0.05, `0` is valid (triage then clears nothing), and `1` or a negative value is refused (exit 2), though core's schema allows 1. The key comes from `JEV_API_KEY`, else `TYPESAFE_API_KEY`; without one `strspc check` exits 3, as without the provider's. There is no fallback: a Jev failure fails its rules (`RE002`). A diff too large for Jev skips triage, and every rule goes to the provider. Triage with a null or static-only `evaluator.provider` is refused (exit 2); `--static-only` skips both. `rule verify` and `rule promote` let triage clear only not-applicable rules. Reported models and cache keys name both (`jev-1.14.0+claude-haiku-5-5`). `strspc doctor` checks the object and the key, and `strspc ci init --force` keeps it and passes `JEV_API_KEY` to the check workflow, once the existing config passes the checks `strspc check` runs (it refuses one that doesn't parse, rather than lose a triage it can't read) |
| `cache.ttl` | How long evaluations and `@latest` lookups stay valid |
| `evaluate_on` | Rule states sent to the evaluator; other states are skipped. Absent, it is D, P and I (SPCFG-012); an empty list evaluates nothing |
| `fail_on` | Rule states whose violations fail the check; other violations are warnings. A rule in one of them that is sent to the evaluator and gets no result counts as violated (SPCFGFAIL-003). Each state must be in `evaluate_on` (D, P and I when absent, SPCFG-012), since only an evaluated rule can be violated (SPCFG-013); the error names every state missing from it, and a `fail_on` that names a state needs an evaluator: an `evaluator.provider` that isn't null, absent or `static-only` (SPCFGFAIL-004, SPCFG-014). Otherwise `strspc check` exits 2, as do `rule verify`, `refs` and `standards`, and `strspc doctor` fails `config.states`. `strspc init --provider null` leaves `fail_on` commented out |
| `refs.coverage` | Coverage sets for `strspc refs`: every rule of `entities`, in `states` (D, P and I by default), must be cited by a file that `files` matches. See [coverage sets](validate.md#check-that-every-rule-is-cited) |

> [!TIP]
> Use `scope: global` for a local realm that governs your code, as the CLI's
> [own config](../.strspc/config.yaml) does, and as `strspc init` and `strspc realm init` suggest.
> `scope: local` limits the rules to files under the source's own directory (SPCFGSRC-005): for
> `./rules/`, the rule files only. A `global` source governs every file of the project
> (SPCFGSRC-004), the rule files under `rules/` and `.strspc/config.yaml` included: they go to the
> evaluator like any other file, and a rule a diff edits goes with it as context (except with
> `check --diff-file`). The tool state strspc writes under `.strspc/` (`verified/` and the
> evaluation cache) and `.beads/issues.jsonl` are never evaluated. A rule of a `local` source is
> `not_applicable`, decided without a request to the provider, when the diff (or `rule verify`'s file
> set) changes no file under that directory; `check --verbose` counts these rules as "not applicable
> by scope". A `local` source must be a directory of the project (SPCFGSRC-006); `strspc doctor`
> warns about one that isn't.

## See how a project stands

`strspc status` shows the configuration, each rule source, rule counts by state and the realm. The
output below is a sample:

```text
$ strspc status
SteerSpec CLI 1.54.0

Config: .strspc/config.yaml
  Evaluator: claude
  Fail on: I
  Cache TTL: 24h0m0s

Sources:
  - github://SteerSpec/strspc-rules@v1.35.0/rules/core (global): pinned, cached, 340 rule(s)
  - ./rules/ (global): local, 22 rule(s)

Rules: 362 total
  61 Draft  197 Published  93 Implemented  1 Abandoned  9 Retired  1 Terminated

Realm: dev.steerspec.cli 0.1.0
  Entities: CFG, CMD, CONV, SEC
  Sub-realms: none
```

It reads the project and fetches nothing from the rule sources, so a source that was never fetched
shows as `not synced`, and `strspc sync` fetches it. Like every command that uses the config, it
first validates `.strspc/config.yaml` against `config.v1`, and downloads that schema into the
[schema cache](reference.md#schema-cache) when no fresh copy is there. Only `@latest` can go stale, once it resolved longer ago
than `cache.ttl`; a pinned source can't. `--json` prints the same report as one document. It exits 0,
also in a project with no configuration, 2 when the configuration can't be parsed or doesn't match
`config.v1` (or that schema is neither cached nor reachable: run `strspc schema fetch`), and 4 when the
`--json` report can't be written.

## Diagnose problems

`status` reports; `strspc doctor` judges. Each check passes, warns or fails, and a warning or a
failure comes with the command that fixes it. The output below is a sample:

```text
$ strspc doctor
strspc doctor v1.36.0

install
  ✓ version    v1.36.0
  ⚠ path       /usr/local/bin/strspc comes first on PATH, not this binary (/Users/me/go/bin/strspc)
               → remove /usr/local/bin/strspc, or put /Users/me/go/bin before it on PATH
...
credentials
  ⚠ provider   ANTHROPIC_API_KEY is not set: strspc check exits 3 until it is
               → export ANTHROPIC_API_KEY, or set evaluator.provider: null and remove fail_on
...
0 failed, 2 warning(s), 15 passed, 1 skipped, 1 info
```

| Group | Checks |
| ----- | ------ |
| `install` | The version is a release, the `strspc` on `PATH` is this binary, and the platform |
| `tools` | `git` is on `PATH`; missing is a failure inside a git repository |
| `config` | `.strspc/config.yaml` exists, parses, matches the cached `config.v1` schema, and has a valid `cache.ttl`, state codes, scopes and provider |
| `credentials` | The provider's API key is set: `ANTHROPIC_API_KEY` for `claude`, `OPENAI_API_KEY` for `openai`; and a GitHub token is sent to the owner of each `github://` source. Values are never printed |
| `sources` | Each source exists, or is cached and not stale |
| `realm` | Each local realm passes `realm validate`, and its core pin accepts the standards it declares |
| `project` | `.strspc/cache/` and `.strspc/cache.db` are git-ignored, and a workflow runs `strspc check` or calls the reusable lint or check workflow |
| `ci` | The workflows `strspc ci init` writes still match what this strspc would write for the repository: see below |

The `ci` checks read the workflows `ci init` wrote back into the inputs it was given, offline. A
workflow counts as one `ci init` wrote when its file and `name:` are the ones `ci init` gives it, such as
`.github/workflows/strspc-lint.yml` named `strspc lint`. A hand-written workflow, even one that calls the
same reusable workflows, is the repository's own: these checks leave it alone, and `project.ci` still
counts it as CI. Two checks read every workflow: `ci.pin`, since an old pin keeps CI on an old strspc
whoever wrote the file, and `ci.protected-paths`, which reads every strspc-pr-review caller.

| Check | Warns when | Fix |
| ----- | ---------- | --- |
| `ci.workflow` | The repository has the other kind's workflow: `strspc-check.yml` in a realm repository, or `strspc-lint.yml` in a consumer. Having none is info | `strspc ci init --kind <kind>`, or `strspc ci init` |
| `ci.pin` | In any workflow, the `cli-version` a job passes to SteerSpec/.github's strspc workflows, or the `version` a `setup-strspc` step installs, is older than the running strspc, so CI lacks the checks added since. `latest` and expressions aren't compared. A pin can be deliberate, so this never fails | In a file `ci init` wrote, `strspc ci update --cli-version <this version>`; in any other, edit the pin in that file |
| `ci.ref` | The `uses: SteerSpec/.github/...@<ref>` differs from the ref `ci init` writes | `strspc ci update --workflow-ref <that ref>` |
| `ci.notice` | A workflow that gates pull requests lacks the notice that the pull request can change or delete it, or has the earlier notice that doesn't name `strspc-required.yml` | `strspc ci update` |
| `ci.path` | A realm workflow's `path` holds no `realm.json` | `strspc ci update --rules-path <the realm directory>` |
| `ci.secret` | The check workflow doesn't pass the API key secret of the provider `.strspc/config.yaml` sets | `strspc ci init --force`, as `ci update` keeps the secrets a workflow passes |
| `ci.protected-paths` | A SteerSpec/strspc-pr-review caller has no `protected-paths`, or one that doesn't cover `.github/workflows/**`. A value set by an expression such as `${{ vars.X }}` can't be read offline and is info | Add `.github/workflows/**` to its `protected-paths` |

`strspc ci update` rewrites a workflow `ci init` wrote from the current template and the inputs it
holds; see [continuous integration](render-and-ci.md#continuous-integration).

Like `status`, doctor only reads: without `--online` it makes no network call, and it never fills a
cache, so what was never fetched (a schema, a source, a realm dependency) is skipped or reported as not cached. Check IDs such as
`credentials.provider` are stable and appear in `--json`, which prints
`{"version", "checks": [{"id", "group", "subject", "status", "message", "remedy"}], "summary"}`.
It exits 0 when no check failed, 1 when one did (or, with `--strict`, when one warned), 2 when the
path can't be read, and 4 when the `--json` report can't be written. A missing API key is a warning,
since lint and realm validation work without it.

`--online` adds the checks that call the GitHub API, and still fills no cache:

| Check | What it checks |
| ----- | -------------- |
| `online.latest` | The version is not older than the latest strspc release (a warning); development builds are skipped, and a failed lookup is a warning |
| `online.sources` | The ref and path of each `github://` source exist. Not found or an invalid token fails; rate limiting is a warning |
| `online.core` | Each `dev.steerspec.core` pin, the core rule source of the config (`github://SteerSpec/strspc-rules@vX.Y.Z/rules/core`) and the core dependency of each local realm, is not older than core's latest release: `core pin v1.31.0, latest v1.32.0` is a warning, never a failure, since rules a newer core added, which a specification may cite, are unknown to the older one. `@latest` passes, a commit SHA or a branch isn't compared, and a failed lookup is a warning |

The GitHub token goes only to the owners it is allowed for, as when fetching sources.
