package coordinator

import (
	"context"
	"sync"
	"time"
)

// Status is the state of a task or of one agent's run.
type Status string

// Task and agent statuses.
const (
	StatusQueued    Status = "queued"
	StatusPlanning  Status = "planning"
	StatusRunning   Status = "running"
	StatusMerging   Status = "merging"
	StatusDone      Status = "done"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
	StatusSkipped   Status = "skipped"
)

func (s Status) finished() bool {
	return s == StatusDone || s == StatusFailed || s == StatusCancelled || s == StatusSkipped
}

// Assignment is the lead's instruction for one agent.
type Assignment struct {
	Agent        string `json:"agent"`
	Instructions string `json:"instructions"`
}

// AgentRun records one agent's part of a task.
type AgentRun struct {
	Agent        string     `json:"agent"`
	Provider     string     `json:"provider"`
	Role         string     `json:"role"`
	Instructions string     `json:"instructions"`
	Status       Status     `json:"status"`
	Output       string     `json:"output,omitempty"`
	Error        string     `json:"error,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	DurationMS   int64      `json:"duration_ms,omitempty"`
}

// Task is one request to the team. Read it through Snapshot.
type Task struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}

	id        string
	prompt    string
	workDir   string
	lead      string
	status    Status
	plan      []Assignment
	runs      []*AgentRun
	final     string
	err       string
	warnings  []string
	createdAt time.Time
	updatedAt time.Time
}

// Snapshot is a point-in-time copy of a task, safe to encode as JSON.
type Snapshot struct {
	ID        string       `json:"id"`
	Task      string       `json:"task"`
	WorkDir   string       `json:"workdir"`
	Lead      string       `json:"lead,omitempty"`
	Status    Status       `json:"status"`
	Plan      []Assignment `json:"plan,omitempty"`
	Agents    []AgentRun   `json:"agents"`
	Final     string       `json:"final,omitempty"`
	Error     string       `json:"error,omitempty"`
	Warnings  []string     `json:"warnings,omitempty"`
	CreatedAt time.Time    `json:"created_at"`
	UpdatedAt time.Time    `json:"updated_at"`
}

// ID returns the task's id.
func (t *Task) ID() string { return t.id }

// Done is closed when the task has finished.
func (t *Task) Done() <-chan struct{} { return t.done }

// Wait blocks until the task finishes or ctx ends.
func (t *Task) Wait(ctx context.Context) error {
	select {
	case <-t.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Snapshot copies the task's current state.
func (t *Task) Snapshot() Snapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := Snapshot{
		ID:        t.id,
		Task:      t.prompt,
		WorkDir:   t.workDir,
		Lead:      t.lead,
		Status:    t.status,
		Plan:      append([]Assignment(nil), t.plan...),
		Agents:    make([]AgentRun, len(t.runs)),
		Final:     t.final,
		Error:     t.err,
		Warnings:  append([]string(nil), t.warnings...),
		CreatedAt: t.createdAt,
		UpdatedAt: t.updatedAt,
	}
	for i, r := range t.runs {
		s.Agents[i] = *r
	}
	return s
}

func (t *Task) update(f func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f()
	t.updatedAt = time.Now()
}

func (t *Task) setStatus(s Status) { t.update(func() { t.status = s }) }

func (t *Task) warn(msg string) { t.update(func() { t.warnings = append(t.warnings, msg) }) }
