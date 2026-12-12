package cmd

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/SteerSpec/strspc-manager/src/entity"

	"github.com/Masterminds/semver/v3"

	"github.com/SteerSpec/strspc-manager/src/remote"
)

// strspcRelease is the repository whose releases online.latest compares with.
var strspcRelease = remote.Ref{Owner: "SteerSpec", Repo: "strspc-CLI"}

// doctorNetworkRemedy is the remedy when GitHub can't be reached at all.
const doctorNetworkRemedy = "check the network connection (and any proxy), then retry"

// doctorOnlineChecks are the checks that call the GitHub API. They run only
// with --online, and read nothing into a cache.
func doctorOnlineChecks(env *doctorEnv, project *doctorProject) []doctorResult {
	if !env.online {
		return nil
	}
	out := append([]doctorResult{doctorLatestCheck(env)}, doctorReachabilityChecks(env, project)...)
	return append(out, doctorCorePinChecks(env, project)...)
}

// latestReleaseRow asks GitHub for the latest release of ref. It returns its
// tag and version, or, when it can't tell, the warning row id reports: not
// knowing the latest release says nothing about the project.
func latestReleaseRow(env *doctorEnv, ref remote.Ref, id, subject string) (string, *semver.Version, *doctorResult) {
	const g = "online"
	warn := func(msg, remedy string) (string, *semver.Version, *doctorResult) {
		r := doctorOutcome(g, id, subject, doctorWarn, msg, remedy)
		return "", nil, &r
	}
	resp, err := getGitHubAPI(env.ctx, env.onlineClient, releasesLatestPath(ref),
		"application/vnd.github+json", remote.TokenForOwner(ref.Owner))
	if err != nil {
		return warn("can't reach GitHub: "+err.Error(), doctorNetworkRemedy)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		msg, rateLimited := githubProblem(resp, ref.Owner)
		remedy := "retry later"
		switch {
		case rateLimited:
			remedy = rateLimitRemedy(ref.Owner)
		case resp.StatusCode == http.StatusUnauthorized:
			remedy = "fix or unset " + tokenEnvVars
		}
		return warn("can't look up the latest release: "+msg, remedy)
	}
	tag, err := decodeReleaseTag(resp, ref)
	if err != nil {
		return warn(err.Error(), "retry later")
	}
	latest, err := semver.NewVersion(tag)
	if err != nil {
		return warn(fmt.Sprintf("the latest release tag %q is not a version", tag), "retry later")
	}
	return tag, latest, nil
}

// doctorLatestCheck compares the running version with the latest strspc
// release. Not knowing the latest release is a warning: it says nothing about
// the project.
func doctorLatestCheck(env *doctorEnv) doctorResult {
	const g = "online"
	v := env.version
	if v == "" || v == "dev" {
		return doctorOutcome(g, "latest", "", doctorSkip, "a development build has no release to compare with", "")
	}
	current, err := semver.NewVersion(v)
	if err != nil {
		return doctorOutcome(g, "latest", "", doctorSkip, fmt.Sprintf("%q is not a release version", v), "")
	}

	tag, latest, problem := latestReleaseRow(env, strspcRelease, "latest", "")
	if problem != nil {
		return *problem
	}

	switch {
	case current.LessThan(latest):
		return doctorOutcome(g, "latest", "", doctorWarn,
			fmt.Sprintf("%s is older than the latest release, %s", v, tag), doctorInstallRemedy)
	case current.Equal(latest):
		return doctorOutcome(g, "latest", "", doctorPass, v+" is the latest release", "")
	default:
		return doctorOutcome(g, "latest", "", doctorPass, fmt.Sprintf("%s is newer than the latest release, %s", v, tag), "")
	}
}

// doctorReachabilityChecks asks GitHub, for each github:// source, whether its
// ref and path exist, sending the token only to the owners it is allowed for.
func doctorReachabilityChecks(env *doctorEnv, project *doctorProject) []doctorResult {
	const g = "online"
	if project.cfg == nil {
		return skipped(g, "no usable configuration", "sources")
	}
	var out []doctorResult
	for _, r := range project.cfg.Rules {
		if !strings.HasPrefix(r.Source, remote.Scheme) {
			continue
		}
		ref, err := remote.ParseGitHub(r.Source)
		if err != nil {
			continue // sources.state reports it
		}
		out = append(out, doctorReachSource(env, r.Source, ref))
	}
	if len(out) == 0 {
		return []doctorResult{doctorOutcome(g, "sources", "", doctorSkip, "no github:// source", "")}
	}
	return out
}

func doctorReachSource(env *doctorEnv, source string, ref remote.Ref) doctorResult {
	const g = "online"
	token := remote.TokenForOwner(ref.Owner)
	get := func(path string) (*http.Response, error) {
		return getGitHubAPI(env.ctx, env.onlineClient, path, "application/vnd.github+json", token)
	}
	target := ref.Owner + "/" + ref.Repo + "@" + ref.Ref

	tag := ref.Ref
	if ref.Ref == remote.LatestRef {
		resp, err := get(releasesLatestPath(ref))
		if err != nil {
			return doctorOutcome(g, "sources", source, doctorFail, target+": unreachable: "+err.Error(), doctorNetworkRemedy)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return unreachableSource(source, target+": resolving latest release", resp, ref.Owner)
		}
		if tag, err = decodeReleaseTag(resp, ref); err != nil {
			return doctorOutcome(g, "sources", source, doctorFail, target+": "+err.Error(), "pin a release tag in .strspc/config.yaml")
		}
		target += " (" + tag + ")"
	}
	if ref.Path != "" {
		target += "/" + ref.Path
	}

	resp, err := get(contentsPath(ref, tag))
	if err != nil {
		return doctorOutcome(g, "sources", source, doctorFail, target+": unreachable: "+err.Error(), doctorNetworkRemedy)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return unreachableSource(source, target, resp, ref.Owner)
	}
	return doctorOutcome(g, "sources", source, doctorPass, target+": reachable", "")
}

// contentsPath is the API path of ref's path (the root when empty) at tag.
func contentsPath(ref remote.Ref, tag string) string {
	p := fmt.Sprintf("/repos/%s/%s/contents", url.PathEscape(ref.Owner), url.PathEscape(ref.Repo))
	if ref.Path != "" {
		segs := strings.Split(ref.Path, "/")
		for i, s := range segs {
			segs[i] = url.PathEscape(s)
		}
		p += "/" + strings.Join(segs, "/")
	}
	return p + "?ref=" + url.QueryEscape(tag)
}

// unreachableSource reports a source GitHub didn't serve: rate limiting is a
// warning, since the source may well exist; anything else fails.
func unreachableSource(source, target string, resp *http.Response, owner string) doctorResult {
	const g = "online"
	msg, rateLimited := githubProblem(resp, owner)
	if rateLimited {
		return doctorOutcome(g, "sources", source, doctorWarn, target+": "+msg, rateLimitRemedy(owner))
	}
	remedy := "fix the source in .strspc/config.yaml"
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		remedy = "fix or unset " + tokenEnvVars
	case resp.StatusCode >= http.StatusInternalServerError:
		remedy = "retry later"
	case resp.StatusCode == http.StatusNotFound && remote.TokenFromEnv() == "":
		remedy += ", or export " + tokenEnvVars + " if it is private"
	case resp.StatusCode == http.StatusNotFound && remote.TokenForOwner(owner) == "":
		remedy += ", or add " + owner + " to " + remote.TokenOwnersEnv + " if it is private"
	}
	return doctorOutcome(g, "sources", source, doctorFail, target+": "+msg, remedy)
}

// githubProblem describes a response other than 200, and reports whether it
// is rate limiting. The body is drained so the connection can be reused.
func githubProblem(resp *http.Response, owner string) (msg string, rateLimited bool) {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	switch {
	case isGitHubRateLimit(resp, body):
		return "rate limited by GitHub", true
	case resp.StatusCode == http.StatusNotFound && remote.TokenFromEnv() == "":
		return "not found (missing, or private and no token is set in " + tokenEnvVars + ")", false
	case resp.StatusCode == http.StatusNotFound && remote.TokenForOwner(owner) == "":
		return "not found (missing, or private and the token is not sent to " + owner + ")", false
	case resp.StatusCode == http.StatusNotFound:
		return "not found", false
	case resp.StatusCode == http.StatusUnauthorized:
		return "HTTP 401: the token in " + tokenEnvVars + " is invalid", false
	default:
		return fmt.Sprintf("HTTP %d", resp.StatusCode), false
	}
}

// isGitHubRateLimit reports a primary rate limit (403 with no requests
// remaining, or 429) or a secondary one, which GitHub sends as a 403 with
// requests still remaining but with Retry-After or a "rate limit" message.
func isGitHubRateLimit(resp *http.Response, body []byte) bool {
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return true
	case http.StatusForbidden:
		return resp.Header.Get("X-RateLimit-Remaining") == "0" ||
			resp.Header.Get("Retry-After") != "" ||
			strings.Contains(strings.ToLower(string(body)), "rate limit")
	default:
		return false
	}
}

func rateLimitRemedy(owner string) string {
	switch {
	case remote.TokenFromEnv() == "":
		return "export " + tokenEnvVars + " to raise the limit, or retry later"
	case remote.TokenForOwner(owner) == "":
		return "add " + owner + " to " + remote.TokenOwnersEnv + " to raise the limit, or retry later"
	default:
		return "retry later"
	}
}

// coreRelease is the repository dev.steerspec.core is released from, with
// release tags vX.Y.Z, as strspc init and realm init pin it.
var coreRelease = remote.Ref{Owner: "SteerSpec", Repo: "strspc-rules"}

// corePinSite is one place the project pins dev.steerspec.core: a rule
// source of .strspc/config.yaml or a realm's dependency, its ref as written
// and the command that moves it.
type corePinSite struct {
	subject, ref, remedy string
}

// doctorCorePins returns the core pins of the project: each github:// rule
// source of SteerSpec/strspc-rules at rules/core, and each local realm's
// dev.steerspec.core dependency from GitHub. A local core is not a pin.
func doctorCorePins(project *doctorProject) []corePinSite {
	var out []corePinSite
	if project.cfg != nil {
		for _, r := range project.cfg.Rules {
			ref, ok := coreSourceRef(r.Source)
			if ok {
				out = append(out, corePinSite{
					r.Source, ref.Ref,
					"run strspc realm dep upgrade " + coreRealmID + " on the realm that pins it, which rewrites this source too, or edit its @ref",
				})
			}
		}
	}
	for _, rd := range project.realmDirs {
		rf, err := entity.LoadRealm(filepath.Join(rd.dir, "realm.json"))
		if err != nil {
			continue // realm.validate reports it
		}
		dep := corePin(rf)
		if dep == nil {
			continue
		}
		ref, ok := coreSourceRef(dep.Source)
		if !ok {
			continue
		}
		out = append(out, corePinSite{
			strings.TrimSuffix(rd.source, "/") + "/realm.json", ref.Ref,
			"strspc realm dep upgrade " + coreRealmID + " --dir " + shellQuote(rd.source),
		})
	}
	return out
}

// coreSourceRef parses source as a github:// reference to the core rules
// (SteerSpec/strspc-rules, rules/core).
func coreSourceRef(source string) (remote.Ref, bool) {
	if !strings.HasPrefix(source, remote.Scheme) {
		return remote.Ref{}, false
	}
	ref, err := remote.ParseGitHub(source)
	if err != nil || !strings.EqualFold(ref.Owner, coreRelease.Owner) || !strings.EqualFold(ref.Repo, coreRelease.Repo) ||
		strings.Trim(ref.Path, "/") != "rules/core" {
		return remote.Ref{}, false
	}
	return ref, true
}

// doctorCorePinChecks compares each core pin with core's latest release.
// An older pin is a warning, never a failure: the project still checks
// against the rules it pinned, but rules a newer core added, which a
// specification may already cite, are unknown to it. @latest follows the
// latest release, and a commit SHA or a branch is no release to compare.
func doctorCorePinChecks(env *doctorEnv, project *doctorProject) []doctorResult {
	const g = "online"
	pins := doctorCorePins(project)
	if len(pins) == 0 {
		return []doctorResult{doctorOutcome(g, "core", "", doctorSkip, "no "+coreRealmID+" pin from GitHub", "")}
	}
	var (
		out     []doctorResult
		tag     string
		latest  *semver.Version
		fetched bool
		problem *doctorResult
	)
	for _, p := range pins {
		switch {
		case p.ref == "latest":
			out = append(out, doctorOutcome(g, "core", p.subject, doctorPass, "follows core's latest release", ""))
			continue
		case !isReleaseRef(p.ref):
			out = append(out, doctorOutcome(g, "core", p.subject, doctorInfo,
				fmt.Sprintf("pinned to %s, not a release tag: not compared with core's latest release", printableText(p.ref)), ""))
			continue
		}
		if !fetched {
			tag, latest, problem = latestReleaseRow(env, coreRelease, "core", p.subject)
			fetched = true
		}
		if problem != nil {
			r := *problem
			r.Subject = p.subject
			out = append(out, r)
			continue
		}
		pinned, err := semver.NewVersion(p.ref)
		if err != nil {
			out = append(out, doctorOutcome(g, "core", p.subject, doctorInfo, fmt.Sprintf("%s is not a version: not compared", printableText(p.ref)), ""))
			continue
		}
		switch {
		case pinned.LessThan(latest):
			out = append(out, doctorOutcome(g, "core", p.subject, doctorWarn,
				fmt.Sprintf("core pin %s, latest %s", p.ref, tag), p.remedy))
		case pinned.Equal(latest):
			out = append(out, doctorOutcome(g, "core", p.subject, doctorPass, p.ref+" is core's latest release", ""))
		default:
			out = append(out, doctorOutcome(g, "core", p.subject, doctorPass, fmt.Sprintf("%s is newer than core's latest release, %s", p.ref, tag), ""))
		}
	}
	return out
}
