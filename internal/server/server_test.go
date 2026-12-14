package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sjsid9/AGENT-coordinator/internal/config"
	"github.com/sjsid9/AGENT-coordinator/internal/coordinator"
)

func newServer(t *testing.T, token string) *httptest.Server {
	t.Helper()
	cfg := &config.Config{Lead: "lead", WorkDir: t.TempDir(), Agents: []config.Agent{
		{Name: "lead", Provider: "mock", Role: "lead"},
		{Name: "a", Provider: "mock", Role: "worker a"},
		{Name: "b", Provider: "mock", Role: "worker b"},
	}}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	c, err := coordinator.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(New(c, token).Handler())
	t.Cleanup(ts.Close)
	return ts
}

func do(t *testing.T, method, url, body, token string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func TestCreateAndWait(t *testing.T) {
	ts := newServer(t, "")
	resp, out := do(t, "POST", ts.URL+"/v1/tasks", `{"task":"build it","wait":true}`, "")
	if resp.StatusCode != 200 || out["status"] != "done" {
		t.Fatalf("%d %v", resp.StatusCode, out)
	}
	if agents := out["agents"].([]any); len(agents) != 2 {
		t.Fatalf("want 2 worker runs, got %d", len(agents))
	}

	id := out["id"].(string)
	resp, got := do(t, "GET", ts.URL+"/v1/tasks/"+id, "", "")
	if resp.StatusCode != 200 || got["id"] != id {
		t.Fatalf("%d %v", resp.StatusCode, got)
	}
	resp, list := do(t, "GET", ts.URL+"/v1/tasks", "", "")
	if resp.StatusCode != 200 || len(list["tasks"].([]any)) != 1 {
		t.Fatalf("%d %v", resp.StatusCode, list)
	}
}

func TestCreateAsyncThenLongPoll(t *testing.T) {
	ts := newServer(t, "")
	resp, out := do(t, "POST", ts.URL+"/v1/tasks", `{"task":"x","agents":["a"],"lead":""}`, "")
	if resp.StatusCode != 202 {
		t.Fatalf("%d %v", resp.StatusCode, out)
	}
	_, got := do(t, "GET", ts.URL+"/v1/tasks/"+out["id"].(string)+"?wait=5s", "", "")
	if got["status"] != "done" {
		t.Fatalf("%v", got)
	}
}

func TestBadRequests(t *testing.T) {
	ts := newServer(t, "")
	for _, body := range []string{`not json`, `{"task":""}`, `{"task":"x","agents":["ghost"]}`, `{"task":"x","bogus":1}`} {
		if resp, _ := do(t, "POST", ts.URL+"/v1/tasks", body, ""); resp.StatusCode != 400 {
			t.Errorf("%s: status %d", body, resp.StatusCode)
		}
	}
	if resp, _ := do(t, "GET", ts.URL+"/v1/tasks/nope", "", ""); resp.StatusCode != 404 {
		t.Errorf("missing task: status %d", resp.StatusCode)
	}
}

func TestAgentsList(t *testing.T) {
	ts := newServer(t, "")
	_, out := do(t, "GET", ts.URL+"/v1/agents", "", "")
	if len(out["agents"].([]any)) != 3 {
		t.Fatalf("%v", out)
	}
}

func TestToken(t *testing.T) {
	ts := newServer(t, "s3cret")
	if resp, _ := do(t, "GET", ts.URL+"/v1/agents", "", ""); resp.StatusCode != 401 {
		t.Fatalf("no token: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "GET", ts.URL+"/v1/agents", "", "wrong"); resp.StatusCode != 401 {
		t.Fatalf("wrong token: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "GET", ts.URL+"/v1/agents", "", "s3cret"); resp.StatusCode != 200 {
		t.Fatalf("right token: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "GET", ts.URL+"/healthz", "", ""); resp.StatusCode != 200 {
		t.Fatalf("healthz should not need a token: %d", resp.StatusCode)
	}
}
