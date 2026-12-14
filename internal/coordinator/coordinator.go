// Package coordinator runs a task across a team of agents: the lead plans,
// the workers run in parallel, and the lead merges their results into one
// answer.
package coordinator

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/sjsid9/AGENT-coordinator/internal/agent"
	"github.com/sjsid9/AGENT-coordinator/internal/config"
)

// maxTasks is how many tasks are kept in memory; the oldest finished ones
// are dropped first.
const maxTasks = 200

// Options adjust one task.
type Options struct {
	// Agents limits the team to these names. Empty means every agent.
	Agents []string `json:"agents,omitempty"`
	// Lead overrides the configured lead. Nil keeps the config's lead;
	// an empty string runs without a lead.
	Lead *string `json:"lead,omitempty"`
	// WorkDir overrides the configured working directory.
	WorkDir string `json:"workdir,omitempty"`
}

// Coordinator owns the team and the tasks it has run.
type Coordinator struct {
	cfg     *config.Config
	runners map[string]agent.Runner

	mu    sync.Mutex
	tasks map[string]*Task
	order []string
}

// New builds a Coordinator from a validated config.
func New(cfg *config.Config) (*Coordinator, error) {
	c := &Coordinator{cfg: cfg, runners: map[string]agent.Runner{}, tasks: map[string]*Task{}}
	for _, a := range cfg.Agents {
		r, err := agent.NewRunner(cfg.Providers, a.Provider, a.Args)
		if err != nil {
			return nil, fmt.Errorf("agent %q: %w", a.Name, err)
		}
		c.runners[a.Name] = r
	}
	return c, nil
}

// SetRunner replaces an agent's runner. Used by tests.
func (c *Coordinator) SetRunner(name string, r agent.Runner) { c.runners[name] = r }

// Config returns the coordinator's config.
func (c *Coordinator) Config() *config.Config { return c.cfg }

// Submit starts a task in the background and returns it at once.
func (c *Coordinator) Submit(prompt string, opt Options) (*Task, error) {
	if prompt == "" {
		return nil, errors.New("task is empty")
	}
	lead := c.cfg.Lead
	if opt.Lead != nil {
		lead = *opt.Lead
	}
	if lead != "" {
		if _, ok := c.cfg.Find(lead); !ok {
			return nil, fmt.Errorf("unknown lead %q", lead)
		}
	}
	team := c.cfg.Agents
	if len(opt.Agents) > 0 {
		team = nil
		for _, name := range opt.Agents {
			a, ok := c.cfg.Find(name)
			if !ok {
				return nil, fmt.Errorf("unknown agent %q", name)
			}
			team = append(team, a)
		}
	}
	workDir := c.cfg.WorkDir
	if opt.WorkDir != "" {
		workDir = opt.WorkDir
	}
	if fi, err := os.Stat(workDir); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("workdir %q is not a directory", workDir)
	}

	// The lead plans and merges; everyone else works. A lead with no one
	// else on the team does the work itself.
	var workers []config.Agent
	for _, a := range team {
		if a.Name != lead {
			workers = append(workers, a)
		}
	}
	if len(workers) == 0 {
		if lead == "" {
			return nil, errors.New("no agents selected")
		}
		l, _ := c.cfg.Find(lead)
		workers = []config.Agent{l}
	}

	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now()
	t := &Task{
		cancel:    cancel,
		done:      make(chan struct{}),
		id:        newID(),
		prompt:    prompt,
		workDir:   workDir,
		lead:      lead,
		status:    StatusQueued,
		createdAt: now,
		updatedAt: now,
	}
	c.store(t)
	go c.run(ctx, t, workers)
	return t, nil
}

// Get returns a task by id.
func (c *Coordinator) Get(id string) (*Task, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.tasks[id]
	return t, ok
}

// List returns snapshots of all kept tasks, newest first.
func (c *Coordinator) List() []Snapshot {
	c.mu.Lock()
	ts := make([]*Task, 0, len(c.order))
	for _, id := range c.order {
		ts = append(ts, c.tasks[id])
	}
	c.mu.Unlock()
	out := make([]Snapshot, 0, len(ts))
	for i := len(ts) - 1; i >= 0; i-- {
		out = append(out, ts[i].Snapshot())
	}
	return out
}

// Cancel stops a running task. It reports whether the task exists.
func (c *Coordinator) Cancel(id string) bool {
	t, ok := c.Get(id)
	if ok {
		t.cancel()
	}
	return ok
}

// Shutdown cancels every running task and waits for them to stop.
func (c *Coordinator) Shutdown(ctx context.Context) {
	c.mu.Lock()
	ts := make([]*Task, 0, len(c.tasks))
	for _, t := range c.tasks {
		ts = append(ts, t)
	}
	c.mu.Unlock()
	for _, t := range ts {
		t.cancel()
	}
	for _, t := range ts {
		_ = t.Wait(ctx)
	}
}

func (c *Coordinator) store(t *Task) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tasks[t.id] = t
	c.order = append(c.order, t.id)
	for len(c.order) > maxTasks {
		dropped := false
		for i, id := range c.order {
			old := c.tasks[id]
			old.mu.Lock()
			fin := old.status.finished()
			old.mu.Unlock()
			if fin {
				delete(c.tasks, id)
				c.order = append(c.order[:i], c.order[i+1:]...)
				dropped = true
				break
			}
		}
		if !dropped {
			return
		}
	}
}

func (c *Coordinator) run(ctx context.Context, t *Task, workers []config.Agent) {
	defer close(t.done)
	defer t.cancel()

	final, status, err := c.execute(ctx, t, workers)
	if ctx.Err() != nil && status != StatusDone {
		status = StatusCancelled
		err = errors.New("task was cancelled")
	}
	t.update(func() {
		t.status = status
		t.final = final
		if err != nil {
			t.err = err.Error()
		}
		for _, r := range t.runs {
			if !r.Status.finished() {
				r.Status = StatusCancelled
			}
		}
	})
}

func (c *Coordinator) execute(ctx context.Context, t *Task, workers []config.Agent) (string, Status, error) {
	lead, hasLead := c.cfg.Find(t.lead)

	// 1. Plan: the lead splits the task between workers.
	plan := make([]Assignment, 0, len(workers))
	for _, w := range workers {
		plan = append(plan, Assignment{Agent: w.Name, Instructions: t.prompt})
	}
	if hasLead && len(workers) > 1 {
		t.setStatus(StatusPlanning)
		out, err := c.call(ctx, lead, t.workDir, planPrompt(lead, workers, t.prompt))
		if ctx.Err() != nil {
			return "", StatusCancelled, ctx.Err()
		}
		if err != nil {
			t.warn(fmt.Sprintf("planning failed, every agent gets the whole task: %v", err))
		} else if p, perr := parsePlan(out, workers); perr != nil {
			t.warn(fmt.Sprintf("could not use the lead's plan, every agent gets the whole task: %v", perr))
		} else {
			plan = p
		}
	}

	runs := make([]*AgentRun, 0, len(workers))
	assigned := map[string]string{}
	for _, a := range plan {
		assigned[a.Agent] = a.Instructions
	}
	for _, w := range workers {
		r := &AgentRun{Agent: w.Name, Provider: w.Provider, Role: w.Role, Status: StatusQueued}
		if instr, ok := assigned[w.Name]; ok {
			r.Instructions = instr
		} else {
			r.Status = StatusSkipped
		}
		runs = append(runs, r)
	}
	t.update(func() {
		t.plan = plan
		t.runs = runs
		t.status = StatusRunning
	})

	// 2. Fan out: run every assigned worker in parallel.
	sem := make(chan struct{}, c.cfg.MaxParallel)
	var wg sync.WaitGroup
	byName := map[string]config.Agent{}
	for _, w := range workers {
		byName[w.Name] = w
	}
	active := 0
	for _, r := range runs {
		if r.Status != StatusSkipped {
			active++
		}
	}
	for _, r := range runs {
		if r.Status == StatusSkipped {
			continue
		}
		wg.Add(1)
		go func(r *AgentRun) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			a := byName[r.Agent]
			start := time.Now()
			t.update(func() { r.Status = StatusRunning; r.StartedAt = &start })
			out, err := c.call(ctx, a, t.workDir, workPrompt(a, t.prompt, r.Instructions, active))
			end := time.Now()
			t.update(func() {
				r.FinishedAt = &end
				r.DurationMS = end.Sub(start).Milliseconds()
				switch {
				case ctx.Err() != nil:
					r.Status = StatusCancelled
				case err != nil:
					r.Status = StatusFailed
					r.Error = err.Error()
				default:
					r.Status = StatusDone
					r.Output = out
				}
			})
		}(r)
	}
	wg.Wait()
	if ctx.Err() != nil {
		return "", StatusCancelled, ctx.Err()
	}

	var done []AgentRun
	for _, r := range t.Snapshot().Agents {
		if r.Status != StatusSkipped {
			done = append(done, r)
		}
	}
	succeeded := 0
	for _, r := range done {
		if r.Status == StatusDone {
			succeeded++
		}
	}
	if succeeded == 0 {
		return joinResults(done), StatusFailed, errors.New("every agent failed")
	}

	// 3. Merge: the lead turns the team's results into one answer.
	if !hasLead || (len(done) == 1 && done[0].Agent == lead.Name) {
		if len(done) == 1 {
			return done[0].Output, StatusDone, nil
		}
		return joinResults(done), StatusDone, nil
	}
	t.setStatus(StatusMerging)
	final, err := c.call(ctx, lead, t.workDir, mergePrompt(lead, t.prompt, done))
	if ctx.Err() != nil {
		return "", StatusCancelled, ctx.Err()
	}
	if err != nil {
		t.warn(fmt.Sprintf("merging failed, showing each agent's answer instead: %v", err))
		return joinResults(done), StatusDone, nil
	}
	return final, StatusDone, nil
}

func (c *Coordinator) call(ctx context.Context, a config.Agent, workDir, prompt string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.cfg.AgentTimeout))
	defer cancel()
	if a.WorkDir != "" {
		workDir = a.WorkDir
	}
	out, err := c.runners[a.Name].Run(ctx, agent.Request{Prompt: prompt, WorkDir: workDir})
	if err == nil && out == "" {
		err = errors.New("agent returned an empty answer")
	}
	return out, err
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
