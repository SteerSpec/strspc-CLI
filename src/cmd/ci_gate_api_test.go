package cmd

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// gateAPIAt returns a gateAPI talking to a server that answers every request
// with status and body. closed shuts the server first, so each request fails
// before any response.
func gateAPIAt(t *testing.T, status int, body string, closed bool) *gateAPI {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	old := githubAPIBase
	githubAPIBase = srv.URL
	t.Cleanup(func() { githubAPIBase = old })
	client := srv.Client()
	if closed {
		srv.Close()
	}
	return &gateAPI{ctx: context.Background(), client: client, owner: "SteerSpec", repo: "demo", token: "test-token"}
}

// gateCalls runs each gateAPI call against a, returning their errors by name.
func gateCalls(a *gateAPI) map[string]error {
	_, vars := a.variables()
	_, branch := a.branchExists("main")
	_, rules := a.branchRequiresPR("main")
	return map[string]error{
		"variables":        vars,
		"branchExists":     branch,
		"branchRequiresPR": rules,
		"setVariable":      a.setVariable("STRSPC_CHECK", "on", true),
		"deleteVariable":   a.deleteVariable("STRSPC_CHECK"),
	}
}

func TestGateAPIUnreachable(t *testing.T) {
	for name, err := range gateCalls(gateAPIAt(t, http.StatusOK, "", true)) {
		if err == nil {
			t.Errorf("%s succeeded against a closed server", name)
		}
	}
}

func TestGateAPIRefusedStatus(t *testing.T) {
	for name, err := range gateCalls(gateAPIAt(t, http.StatusInternalServerError, `{"message":"boom"}`, false)) {
		if err == nil || !strings.Contains(err.Error(), "HTTP 500") {
			t.Errorf("%s: error = %v, want the status", name, err)
		}
	}
}

func TestGateAPIUndecodableBody(t *testing.T) {
	a := gateAPIAt(t, http.StatusOK, "not json", false)
	if _, err := a.variables(); err == nil || !strings.Contains(err.Error(), "decoding the variables") {
		t.Errorf("variables: %v", err)
	}
	if _, err := a.branchRequiresPR("main"); err == nil || !strings.Contains(err.Error(), "decoding the rules") {
		t.Errorf("branchRequiresPR: %v", err)
	}
}

func TestGateVarNamedUnknownPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("an unknown gate variable didn't panic")
		}
	}()
	gateVarNamed("NO_SUCH_VARIABLE")
}

func TestGatePlanWantUnknown(t *testing.T) {
	if w := (&gatePlan{}).want("NO_SUCH_VARIABLE"); w != nil {
		t.Errorf("want = %+v, want nil", w)
	}
}

func TestGateAPIEncodingError(t *testing.T) {
	a := gateAPIAt(t, http.StatusOK, "", false)
	if _, err := a.do(http.MethodPost, "/x", func() {}); err == nil || !strings.Contains(err.Error(), "encoding the request") {
		t.Errorf("do: %v", err)
	}
}
