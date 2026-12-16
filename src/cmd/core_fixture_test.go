package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/SteerSpec/strspc-manager/src/entity"
)

// withCoreDep gives the realm in dir the dependency on dev.steerspec.core
// every realm but core and a sub-realm declares (RLM-031, RM034): a local
// core realm beside dir, at manifestMinCore, holding the schemas dir/_schema
// holds, so validation stays offline and RM015 finds the copies equal.
// A realm that declares core already is left as it is. The directory holding
// both is made a repository, which the core source must resolve inside.
func withCoreDep(t *testing.T, dir string) {
	t.Helper()
	if rf, err := entity.LoadRealm(filepath.Join(dir, "realm.json")); err == nil && corePin(rf) != nil {
		return
	}
	makeRepo(t, filepath.Dir(filepath.Clean(dir)))
	core := filepath.Join(filepath.Dir(filepath.Clean(dir)), "core")
	version := manifestMinCore.String()
	writeRefsFile(t, core, "realm.json", fmt.Sprintf(
		`{"$schema": "./_schema/realm.v1.schema.json", "realm": {"id": %q, "title": "core", "version": %q}, "dependencies": []}`, coreRealmID, version,
	))
	if entries, err := os.ReadDir(filepath.Join(dir, "_schema")); err == nil {
		for _, e := range entries {
			data, err := os.ReadFile(filepath.Join(dir, "_schema", e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			writeRefsFile(t, core, filepath.Join("_schema", e.Name()), string(data))
		}
	}
	editRealmJSON(t, dir, func(m map[string]any) {
		deps, _ := m["dependencies"].([]any)
		m["dependencies"] = append(deps, map[string]any{"realm_id": coreRealmID, "version": version, "source": "../core"})
	})
}
