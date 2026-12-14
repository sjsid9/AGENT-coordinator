package coordinator

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sjsid9/AGENT-coordinator/internal/agent"
	"github.com/sjsid9/AGENT-coordinator/internal/config"
)

func newTeam(t *testing.T, lead string, names ...string) *Coordinator {
	t.Helper()
	cfg := &config.Config{Lead: lead, WorkDir: t.TempDir()}
	for _, n := range names {
		cfg.Agents = append(cfg.Agents, config.Agent{Name: n, Provider: "mock", Role: n + " role"})
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func wait(t *testing.T, task *Task) Snapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := task.Wait(ctx); err != nil {
		t.Fatal("task did not finish")
	}
	return task.Snapshot()
}

// recorder captures every prompt an agent receives.
type recorder struct {
	mu      sync.Mutex
	prompts []string
	reply   func(prompt string) (string, error)
}

func (r *recorder) Run(ctx context.Context, req agent.Request) (string, error) {
	r.mu.Lock()
	r.prompts = append(r.prompts, req.Prompt)
	r.mu.Unlock()
	return r.reply(req.Prompt)
}

func TestPlanFanoutMerge(t *testing.T) {
	c := newTeam(t, "lead", "lead", "backend", "frontend")
	lead := &recorder{reply: func(p string) (string, error) {
		if strings.Contains(p, agent.PlanMarker) {
			return "Here is the plan:\n```json\n" +
				`{"assignments":[{"agent":"backend","instructions":"build the API"},{"agent":"frontend","instructions":"build the UI"},{"agent":"ghost","instructions":"x"}]}` +
				"\n```", nil
		}
		return "MERGED ANSWER", nil
	}}
	backend := &recorder{reply: func(string) (string, error) { return "api done", nil }}
	frontend := &recorder{reply: func(string) (string, error) { return "ui done", nil }}
	c.SetRunner("lead", lead)
	c.SetRunner("backend", backend)
	c.SetRunner("frontend", frontend)

	task, err := c.Submit("build a todo app", Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := wait(t, task)

	if s.Status != StatusDone || s.Final != "MERGED ANSWER" {
		t.Fatalf("status %s final %q err %q", s.Status, s.Final, s.Error)
	}
	if len(s.Plan) != 2 {
		t.Fatalf("plan should drop the unknown agent: %+v", s.Plan)
	}
	if !strings.Contains(backend.prompts[0], "build the API") || !strings.Contains(backend.prompts[0], "backend role") {
		t.Fatalf("backend prompt missing assignment or role:\n%s", backend.prompts[0])
	}
	if len(lead.prompts) != 2 {
		t.Fatalf("lead should plan and merge, got %d calls", len(lead.prompts))
	}
	merge := lead.prompts[1]
	if !strings.Contains(merge, "api done") || !strings.Contains(merge, "ui done") {
		t.Fatalf("merge prompt missing results:\n%s", merge)
	}
}

func TestBadPlanFallsBackToWholeTask(t *testing.T) {
	c := newTeam(t, "lead", "lead", "a", "b")
	c.SetRunner("lead", agent.FuncRunner(func(ctx context.Context, r agent.Request) (string, error) {
		if strings.Contains(r.Prompt, agent.PlanMarker) {
			return "sorry, no JSON here", nil
		}
		return "merged", nil
	}))
	task, _ := c.Submit("do it", Options{})
	s := wait(t, task)
	if s.Status != StatusDone || len(s.Warnings) == 0 {
		t.Fatalf("want done with a warning, got %s %v", s.Status, s.Warnings)
	}
	for _, a := range s.Agents {
		if a.Instructions != "do it" || a.Status != StatusDone {
			t.Fatalf("agent %s: %+v", a.Agent, a)
		}
	}
}

func TestSkippedAgentIsNotRun(t *testing.T) {
	c := newTeam(t, "lead", "lead", "a", "b")
	c.SetRunner("lead", agent.FuncRunner(func(ctx context.Context, r agent.Request) (string, error) {
		if strings.Contains(r.Prompt, agent.PlanMarker) {
			return `{"assignments":[{"agent":"a","instructions":"only a"}]}`, nil
		}
		return "merged", nil
	}))
	called := false
	c.SetRunner("b", agent.FuncRunner(func(ctx context.Context, r agent.Request) (string, error) {
		called = true
		return "x", nil
	}))
	s := wait(t, must(c.Submit("task", Options{})))
	if called {
		t.Fatal("b was not assigned work but was run")
	}
	if s.Agents[1].Status != StatusSkipped {
		t.Fatalf("b status = %s", s.Agents[1].Status)
	}
}

func TestOneWorkerFailsOthersSucceed(t *testing.T) {
	c := newTeam(t, "lead", "lead", "a", "b")
	c.SetRunner("b", agent.FuncRunner(func(ctx context.Context, r agent.Request) (string, error) {
		return "", errors.New("b crashed")
	}))
	s := wait(t, must(c.Submit("task", Options{})))
	if s.Status != StatusDone {
		t.Fatalf("status %s", s.Status)
	}
	if s.Agents[1].Status != StatusFailed || !strings.Contains(s.Agents[1].Error, "b crashed") {
		t.Fatalf("b: %+v", s.Agents[1])
	}
}

func TestAllWorkersFail(t *testing.T) {
	c := newTeam(t, "", "a", "b")
	fail := agent.FuncRunner(func(ctx context.Context, r agent.Request) (string, error) { return "", errors.New("nope") })
	c.SetRunner("a", fail)
	c.SetRunner("b", fail)
	s := wait(t, must(c.Submit("task", Options{})))
	if s.Status != StatusFailed {
		t.Fatalf("status %s", s.Status)
	}
}

func TestNoLeadJoinsAnswers(t *testing.T) {
	c := newTeam(t, "", "a", "b")
	s := wait(t, must(c.Submit("task", Options{})))
	if s.Status != StatusDone || !strings.Contains(s.Final, "## a") || !strings.Contains(s.Final, "## b") {
		t.Fatalf("final:\n%s", s.Final)
	}
}

func TestLeadAloneDoesTheWork(t *testing.T) {
	c := newTeam(t, "lead", "lead", "other")
	s := wait(t, must(c.Submit("task", Options{Agents: []string{"lead"}})))
	if s.Status != StatusDone || len(s.Agents) != 1 || s.Agents[0].Agent != "lead" {
		t.Fatalf("%+v", s)
	}
	if !strings.HasPrefix(s.Final, "mock answer") {
		t.Fatalf("final %q", s.Final)
	}
}

func TestCancel(t *testing.T) {
	c := newTeam(t, "", "a")
	c.SetRunner("a", agent.FuncRunner(func(ctx context.Context, r agent.Request) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}))
	task := must(c.Submit("task", Options{}))
	time.Sleep(50 * time.Millisecond)
	c.Cancel(task.ID())
	s := wait(t, task)
	if s.Status != StatusCancelled || s.Agents[0].Status != StatusCancelled {
		t.Fatalf("status %s, agent %s", s.Status, s.Agents[0].Status)
	}
}

func TestSubmitValidation(t *testing.T) {
	c := newTeam(t, "lead", "lead", "a")
	cases := map[string]struct {
		task string
		opt  Options
	}{
		"empty task":    {"", Options{}},
		"unknown agent": {"x", Options{Agents: []string{"ghost"}}},
		"unknown lead":  {"x", Options{Lead: ptr("ghost")}},
		"bad workdir":   {"x", Options{WorkDir: "/does/not/exist"}},
	}
	for name, tc := range cases {
		if _, err := c.Submit(tc.task, tc.opt); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestMaxParallel(t *testing.T) {
	c := newTeam(t, "", "a", "b", "c", "d")
	c.cfg.MaxParallel = 2
	var mu sync.Mutex
	running, peak := 0, 0
	slow := agent.FuncRunner(func(ctx context.Context, r agent.Request) (string, error) {
		mu.Lock()
		running++
		if running > peak {
			peak = running
		}
		mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		return "ok", nil
	})
	for _, n := range []string{"a", "b", "c", "d"} {
		c.SetRunner(n, slow)
	}
	wait(t, must(c.Submit("task", Options{})))
	if peak > 2 {
		t.Fatalf("peak concurrency %d > 2", peak)
	}
}

func TestParsePlanMergesDuplicates(t *testing.T) {
	workers := []config.Agent{{Name: "a"}}
	p, err := parsePlan(`{"assignments":[{"agent":"a","instructions":"one"},{"agent":"a","instructions":"two"}]}`, workers)
	if err != nil || len(p) != 1 || p[0].Instructions != "one\n\ntwo" {
		t.Fatalf("%+v %v", p, err)
	}
}

func must(t *Task, err error) *Task {
	if err != nil {
		panic(err)
	}
	return t
}

func ptr(s string) *string { return &s }
