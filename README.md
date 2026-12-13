<div align="center">

<img src="https://steerspec.dev/assets/logo-transparent.svg" alt="SteerSpec logo" width="96" height="96">

# SteerSpec CLI

**Author, validate and enforce behavioral rules from the command line.**

[![CI](https://img.shields.io/github/actions/workflow/status/SteerSpec/strspc-CLI/ci.yml?label=CI&labelColor=161B22)](https://github.com/SteerSpec/strspc-CLI/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/SteerSpec/strspc-CLI?labelColor=161B22&color=161B22)](https://github.com/SteerSpec/strspc-CLI/releases)
[![Go](https://img.shields.io/github/go-mod/go-version/SteerSpec/strspc-CLI?labelColor=161B22&color=161B22)](go.mod)
[![License](https://img.shields.io/badge/License-Apache_2.0-161B22?labelColor=161B22)](LICENSE)

[Install](#installation) · [Quick start](#quick-start) · [Where to go](#where-to-go) ·
[Governance](#governance) · [Security](#security) · [Community](#community)

</div>

`strspc` is the command-line tool, built on the [strspc-manager](https://github.com/SteerSpec/strspc-manager)
engine, for engineers who keep behavioral rules as structured JSON next to the code they govern.
It writes rule files with valid versions and hashes, validates them and their lifecycle, and asks an
AI evaluator whether a code change complies; authoring and validation run locally, with no backend
service of ours (remote rule sources, dependencies and schemas are fetched over the network).

**Status.** The [latest release](https://github.com/SteerSpec/strspc-CLI/releases/latest) is under the
[Apache 2.0 licence](LICENSE). `strspc check` sends the diff to an AI provider: Claude, with an
`ANTHROPIC_API_KEY`, or OpenAI, experimental, with an `OPENAI_API_KEY` (see [Work in progress](docs/reference.md#work-in-progress)). The
hosted service is planned and not available.

## Installation

Each [release](https://github.com/SteerSpec/strspc-CLI/releases) has builds for macOS, Linux and
<!-- strspc-refs: ignore -->
Windows, each for amd64 and arm64, and a `strspc-CLI_<version>_checksums.txt` file with their SHA-256
sums. The commands below install 1.48.0; replace it with the [latest
release](https://github.com/SteerSpec/strspc-CLI/releases/latest).

**macOS: Homebrew**

```bash
brew install --cask SteerSpec/tap/strspc
```

Homebrew can refuse to load a cask from a third-party tap until you trust it. If brew refuses, run
`brew trust --cask SteerSpec/tap/strspc` (or `brew trust SteerSpec/tap`) and retry.

The macOS binaries are signed and notarized when the release has its five `MACOS_*` signing secrets
configured.

**Linux, or macOS without Homebrew**

```bash
VERSION=1.48.0
OS=linux     # or darwin for macOS
ARCH=amd64   # or arm64
ARCHIVE="strspc-CLI_${VERSION}_${OS}_${ARCH}.tar.gz"
BASE=https://github.com/SteerSpec/strspc-CLI/releases/download/v$VERSION
curl -fsSLO "$BASE/$ARCHIVE"
curl -fsSLO "$BASE/strspc-CLI_${VERSION}_checksums.txt"
sha256sum --check --ignore-missing "strspc-CLI_${VERSION}_checksums.txt"   # macOS: shasum -a 256 --check --ignore-missing …
tar -xzf "$ARCHIVE" strspc
sudo install strspc /usr/local/bin/strspc
```

**Windows** (PowerShell)

```powershell
$Version = "1.48.0"
$Arch = "amd64"   # or arm64
$Base = "https://github.com/SteerSpec/strspc-CLI/releases/download/v$Version"
$Zip = "strspc-CLI_${Version}_windows_${Arch}.zip"
Invoke-WebRequest "$Base/$Zip" -OutFile $Zip
Invoke-WebRequest "$Base/strspc-CLI_${Version}_checksums.txt" -OutFile checksums.txt
$Want = (Select-String -Path checksums.txt -SimpleMatch $Zip).Line.Split(" ")[0]
if ((Get-FileHash $Zip -Algorithm SHA256).Hash -ne $Want) { throw "checksum mismatch" }
$Dir = "$env:LOCALAPPDATA\Programs\strspc"
Expand-Archive $Zip -DestinationPath $Dir -Force
$UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
[Environment]::SetEnvironmentVariable("Path", "$UserPath;$Dir", "User")
```

Open a new terminal so that `strspc` is on your `PATH`. The Linux and Windows binaries are not
code-signed, so SmartScreen may warn on the first run of the Windows build.

**GitHub Actions**

The composite action installs a release for the runner and verifies its checksum:

```yaml
- uses: SteerSpec/strspc-CLI/.github/actions/setup-strspc@v1.36.0
  with:
    version: "latest"       # the default, or a release such as "1.36.0"
    # cache: "true"         # keep the archive in the Actions cache (default: SteerSpec repositories only)
- run: strspc version
```

With `cache`, the archive is downloaded only on a cache miss. The checksum and build provenance are
still verified on every run. A cached archive that doesn't match the release checksum is downloaded
again.

**From source** (Go 1.26+)

```bash
git clone https://github.com/SteerSpec/strspc-CLI.git
cd strspc-CLI
make build    # produces ./strspc
```

Use `make build`: `go install` names the binary `src` after the package directory, and leaves out
the version information.

## Quick start

```bash
# Consume the core rules
strspc init

# Author rules in your own realm, which depends on the latest core release
# (--core-version X.Y.Z pins another)
strspc realm init --dir rules --id com.acme.app --title "Acme App"
strspc realm add CFG --title "Configuration"
strspc rule add CFG --body "The CLI MUST write a config file." --added-by github:alice

# Validate them
strspc lint rules/ --strict
strspc realm validate rules/ --recursive --strict

# Evaluate your code: structural checks first, then Claude
strspc check --static-only
ANTHROPIC_API_KEY=... strspc check
```

Add `./rules/` to `.strspc/config.yaml` to
[evaluate your own realm](docs/configuration.md#configure-a-project).

### See a rule enforced

No API key is needed. In a new, empty directory, publish a rule, commit it, then edit its text by
hand: `strspc diff` refuses the edit.

```bash
git init -b main
strspc realm init --id com.example.demo --title "Demo realm"
strspc realm add CFG --title "Configuration"
strspc rule add CFG --body "The CLI MUST write a config file." --added-by github:alice
strspc rule promote CFG-001
git add ./rules && git commit -m 'Publish CFG-001'
# Edit the body of CFG-001 in rules/CFG.json, for example to "The CLI MUST write a YAML config file."
strspc diff rules/ --base HEAD
```

`strspc diff` exits 1:

```text
[error] RD007: rule_set.version must be a valid semver and strictly higher than "0.2.0", got "0.2.0" (rules/CFG.json: CFG/rule_set.version)
[error] RD009: rule_set.timestamp must be updated (rules/CFG.json: CFG/rule_set.timestamp)
[error] RD002: rule body is immutable in state "P": supersede the rule to change its body (rules/CFG.json: CFG/CFG-001)
[error] RD008: rule_set.hash mismatch: computed "blake3:…", file has "blake3:…" (rules/CFG.json: CFG/rule_set.hash)

4 error(s), 0 warning(s)
Error: diff found 4 error(s)
```

RD002 is the lifecycle check: a Published rule's text is final. The other three errors come from
editing the file by hand, which leaves the version, timestamp and hash stale. To change a Published
rule, `strspc rule supersede` it ([Author rules](docs/author-rules.md)). From `realm init` to
`rule promote`, each command above prints the next one to run, and `strspc --help` lists the whole
path.

## Where to go

| I want to | Go to |
| --------- | ----- |
| Install `strspc` | [Installation](#installation) |
| Write and promote my first rule | [Quick start](#quick-start), [See a rule enforced](#see-a-rule-enforced), [Author rules](docs/author-rules.md) |
| Understand entities, rules and realms | [Concepts](docs/architecture.md#concepts) |
| See how the CLI, the manager and the rules fit together | [Architecture](docs/architecture.md#architecture) |
| Find a command | [Commands](docs/architecture.md#commands) |
| Configure a project | [Configure a project](docs/configuration.md#configure-a-project) |
| See how a project stands, or diagnose my setup | [Status and doctor](docs/configuration.md#see-how-a-project-stands) |
| Give an AI agent the strspc workflow | `strspc skill --install` writes `.claude/skills/strspc/SKILL.md` |
| Validate rules and their lifecycle | [Validate rules](docs/validate.md#validate-rules) |
| Check that docs cite live rules | [Validate rule citations](docs/validate.md#validate-rule-citations) |
| Understand a diagnostic code | [Understand a diagnostic](docs/validate.md#understand-a-diagnostic) |
| Check a code change against my rules | [Check code changes](docs/check.md) |
| Render rules to Markdown | [Render rules](docs/render-and-ci.md#render-rules) |
| Run SteerSpec in CI | [Continuous integration](docs/render-and-ci.md#continuous-integration) |
| Map rules to an external standard | [Report coverage of a standard](docs/standards.md) |
| Fail CI when standards coverage weakens | [Gate CI on coverage](docs/standards.md#gate-ci-on-coverage) |
| Publish a standard as a Standard Realm | [Author a Standard Realm](docs/author-rules.md#author-a-standard-realm) |
| Look up an environment variable or schema URL | [Reference](docs/reference.md) |
| See what is not implemented yet | [Work in progress](docs/reference.md#work-in-progress) |
| Build and contribute | [Development](docs/development.md) |
| Release | [Branching and releases](docs/releases.md) |
| Report a vulnerability | [Security](#security) |

## Governance

Open source software by Consulare.

Consulare is the copyright holder named in the [NOTICE](NOTICE) file, and the code is licensed under
the [Apache 2.0 licence](LICENSE).

### Development

Build, test and commit conventions are in [Development](docs/development.md), and the
[SteerSpec contributing guide](https://github.com/SteerSpec/.github/blob/v1.2.0/CONTRIBUTING.md)
applies to every contribution.

### Branching and releases

The branch flow, the release steps and what to do when a commit is dropped from a changelog are in
[Branching and releases](docs/releases.md).

## Security

Report a vulnerability privately: on this repository, go to **Security**, then **Report a
vulnerability**, or open the [advisory form](https://github.com/SteerSpec/strspc-CLI/security/advisories/new).
Do not open a public issue, discussion or pull request for a security problem.
[SECURITY.md](SECURITY.md) covers supported versions, what happens after a report, and the time
frames for updating strspc's dependencies.

## Community

Participation follows the [SteerSpec code of conduct](https://github.com/SteerSpec/.github/blob/v1.2.0/CODE_OF_CONDUCT.md).
To contribute, read the [contributing guide](https://github.com/SteerSpec/.github/blob/v1.2.0/CONTRIBUTING.md).

## License

Apache 2.0, see [LICENSE](LICENSE).
