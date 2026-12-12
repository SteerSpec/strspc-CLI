package cmd

import (
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// The fixtures pin old core releases on purpose: never the current pin,
// which the core-pin job rewrites.
const latestCoreRelease = "/repos/SteerSpec/strspc-rules/releases/latest?"

// coreSourceAt is the core rule source at ref, as strspc init writes it.
func coreSourceAt(ref string) string {
	return "github://SteerSpec/strspc-rules@" + ref + "/rules/core"
}

// doctorCoreProject writes a project whose config pins core at configRef and
// whose local realm in rules/ depends on core at realmVersion (none when "").
func doctorCoreProject(t *testing.T, configRef, realmVersion string) string {
	t.Helper()
	dir := writeDoctorProject(t, "rules:\n  - source: "+coreSourceAt(configRef)+"\n    scope: global\n  - source: ./rules/\n    scope: global\n")
	deps := ""
	if realmVersion != "" {
		deps = `{"realm_id": "dev.steerspec.core", "version": "` + realmVersion + `", "source": "` + coreSourceAt("v"+realmVersion) + `"}`
	}
	writeRealmManifest(t, dir+"/rules", "dev.example", deps)
	return dir
}

func TestDoctorOnlineCorePin(t *testing.T) {
	tests := []struct {
		name             string
		configRef, realm string
		latest           fakeGitHubReply
		want             map[string]string // subject -> status
		message          map[string]string // subject -> message substring
	}{
		{
			name: "both older", configRef: "v1.20.0", realm: "1.21.0", latest: release("v1.25.0"),
			want: map[string]string{coreSourceAt("v1.20.0"): doctorWarn, "./rules/realm.json": doctorWarn},
			message: map[string]string{
				coreSourceAt("v1.20.0"): "core pin v1.20.0, latest v1.25.0",
				"./rules/realm.json":    "core pin v1.21.0, latest v1.25.0",
			},
		},
		{
			name: "current and newer", configRef: "v1.25.0", realm: "1.26.0", latest: release("v1.25.0"),
			want: map[string]string{coreSourceAt("v1.25.0"): doctorPass, "./rules/realm.json": doctorPass},
			message: map[string]string{
				coreSourceAt("v1.25.0"): "is core's latest release",
				"./rules/realm.json":    "newer than core's latest release",
			},
		},
		{
			name: "@latest", configRef: "latest", realm: "", latest: release("v1.25.0"),
			want:    map[string]string{coreSourceAt("latest"): doctorPass},
			message: map[string]string{coreSourceAt("latest"): "follows core's latest release"},
		},
		{
			name: "unknown latest", configRef: "v1.20.0", realm: "", latest: rateLimited,
			want:    map[string]string{coreSourceAt("v1.20.0"): doctorWarn},
			message: map[string]string{coreSourceAt("v1.20.0"): "can't look up the latest release"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeDoctorHost(t)
			fakeGitHub(t, map[string]fakeGitHubReply{latestCLIRelease: release("v1.0.0"), latestCoreRelease: tt.latest})
			report, _ := runDoctorJSON(t, doctorCoreProject(t, tt.configRef, tt.realm), "--online")
			for subject, status := range tt.want {
				c := assertDoctorStatus(t, report, "online.core", subject, status)
				testutil.AssertContains(t, c.Message, tt.message[subject])
				if status == doctorWarn && c.Remedy == "" {
					t.Errorf("%s: a warning with no remedy", subject)
				}
			}
			assertOnlineRemedies(t, report)
		})
	}
}

// A pin that is no release tag, a commit SHA, is noted and not compared; no
// core pin at all skips the check; without --online nothing is asked.
func TestDoctorOnlineCorePinNotCompared(t *testing.T) {
	fakeDoctorHost(t)
	requests := fakeGitHub(t, map[string]fakeGitHubReply{latestCLIRelease: release("v1.0.0"), latestCoreRelease: release("v1.25.0")})
	sha := "0123456789abcdef0123456789abcdef01234567"
	report, _ := runDoctorJSON(t, doctorCoreProject(t, sha, ""), "--online")
	c := assertDoctorStatus(t, report, "online.core", coreSourceAt(sha), doctorInfo)
	testutil.AssertContains(t, c.Message, "not a release tag")
	for _, r := range requests() {
		if strings.HasPrefix(r.target, "/repos/SteerSpec/strspc-rules/releases") {
			t.Errorf("asked for core's latest release with no release pin: %s", r.target)
		}
	}

	report, _ = runDoctorJSON(t, writeDoctorProject(t, "rules:\n  - source: github://acme/rules@v1.0.0/rules\n    scope: global\n"), "--online")
	assertDoctorStatus(t, report, "online.core", "", doctorSkip)

	report, _ = runDoctorJSON(t, doctorCoreProject(t, "v1.20.0", ""))
	for _, ch := range report.Checks {
		if ch.ID == "online.core" {
			t.Errorf("online.core without --online: %+v", ch)
		}
	}
}
