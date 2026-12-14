// Package agent runs coding-agent CLIs (Claude Code, Codex, Cursor) as
// non-interactive subprocesses and returns their final answer as text.
package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Placeholders that may appear in a provider's argument list.
const (
	// PromptPlaceholder is replaced with the full prompt text.
	PromptPlaceholder = "{prompt}"
	// OutputFilePlaceholder is replaced with the path of a temporary file.
	// When present, the agent's answer is read from that file instead of stdout.
	OutputFilePlaceholder = "{output_file}"
)

// Request is one unit of work for an agent.
type Request struct {
	Prompt  string
	WorkDir string
}

// Runner executes a prompt and returns the agent's answer.
type Runner interface {
	Run(ctx context.Context, req Request) (string, error)
}

// CLIRunner runs an agent CLI as a subprocess.
type CLIRunner struct {
	Command string
	Args    []string
	Env     []string // extra KEY=VALUE pairs added to the parent environment
}

// Run implements Runner.
func (c *CLIRunner) Run(ctx context.Context, req Request) (string, error) {
	if c.Command == "" {
		return "", errors.New("agent: empty command")
	}
	path, err := exec.LookPath(c.Command)
	if err != nil {
		return "", fmt.Errorf("agent: %q not found on PATH: %w", c.Command, err)
	}

	var outFile string
	args := make([]string, 0, len(c.Args))
	promptUsed := false
	for _, a := range c.Args {
		if strings.Contains(a, OutputFilePlaceholder) {
			if outFile == "" {
				f, err := os.CreateTemp("", "agent-out-*.txt")
				if err != nil {
					return "", fmt.Errorf("agent: temp file: %w", err)
				}
				outFile = f.Name()
				f.Close()
				defer os.Remove(outFile)
			}
			a = strings.ReplaceAll(a, OutputFilePlaceholder, outFile)
		}
		if strings.Contains(a, PromptPlaceholder) {
			promptUsed = true
			a = strings.ReplaceAll(a, PromptPlaceholder, req.Prompt)
		}
		args = append(args, a)
	}

	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = req.WorkDir
	cmd.Env = append(os.Environ(), c.Env...)
	if !promptUsed {
		// No {prompt} in the args: send the prompt on stdin instead.
		cmd.Stdin = strings.NewReader(req.Prompt)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	setProcessGroup(cmd)
	cmd.WaitDelay = 5 * time.Second

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("agent: %s stopped: %w", c.Command, ctx.Err())
		}
		detail := tail(stderr.String(), 2000)
		if detail == "" {
			// Some CLIs (Claude Code, for one) print errors to stdout.
			detail = tail(stdout.String(), 2000)
		}
		return "", fmt.Errorf("agent: %s failed: %w: %s", c.Command, err, detail)
	}

	if outFile != "" {
		b, err := os.ReadFile(outFile)
		if err == nil && len(bytes.TrimSpace(b)) > 0 {
			return strings.TrimSpace(string(b)), nil
		}
	}
	return strings.TrimSpace(stdout.String()), nil
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

// FuncRunner adapts a function to the Runner interface. Useful for tests
// and the built-in "mock" provider.
type FuncRunner func(ctx context.Context, req Request) (string, error)

// Run implements Runner.
func (f FuncRunner) Run(ctx context.Context, req Request) (string, error) { return f(ctx, req) }
