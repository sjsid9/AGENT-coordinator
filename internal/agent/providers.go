package agent

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// Provider describes how to launch one kind of agent CLI.
type Provider struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Env     []string `json:"env,omitempty"`
}

// DefaultProviders are the built-in presets. Each runs the CLI headless and
// prints only the final answer. Any of them can be overridden in the config.
func DefaultProviders() map[string]Provider {
	return map[string]Provider{
		// Claude Code: print mode, plain-text answer.
		"claude": {
			Command: "claude",
			Args:    []string{"-p", "--output-format", "text", PromptPlaceholder},
		},
		// OpenAI Codex CLI: non-interactive exec, last message written to a file.
		"codex": {
			Command: "codex",
			Args:    []string{"exec", "--skip-git-repo-check", "--color", "never", "-o", OutputFilePlaceholder, PromptPlaceholder},
		},
		// Cursor CLI: print mode, plain-text answer.
		"cursor": {
			Command: "cursor-agent",
			Args:    []string{"-p", "--output-format", "text", PromptPlaceholder},
		},
	}
}

// MockProvider is the name of the built-in fake agent, which needs no CLI.
const MockProvider = "mock"

// NewRunner builds a Runner for a provider name, applying extra arguments
// (inserted before the prompt) on top of the provider's own.
func NewRunner(providers map[string]Provider, name string, extraArgs []string) (Runner, error) {
	if name == MockProvider {
		return mockRunner(), nil
	}
	p, ok := providers[name]
	if !ok {
		names := make([]string, 0, len(providers)+1)
		for n := range providers {
			names = append(names, n)
		}
		names = append(names, MockProvider)
		sort.Strings(names)
		return nil, fmt.Errorf("unknown provider %q (known: %s)", name, strings.Join(names, ", "))
	}
	return &CLIRunner{Command: p.Command, Args: insertBeforePrompt(p.Args, extraArgs), Env: p.Env}, nil
}

// insertBeforePrompt puts extra args just before the {prompt} argument so
// flags such as --model are parsed as options, not as part of the prompt.
func insertBeforePrompt(args, extra []string) []string {
	if len(extra) == 0 {
		return append([]string(nil), args...)
	}
	out := make([]string, 0, len(args)+len(extra))
	inserted := false
	for _, a := range args {
		if !inserted && a == PromptPlaceholder {
			out = append(out, extra...)
			inserted = true
		}
		out = append(out, a)
	}
	if !inserted {
		out = append(out, extra...)
	}
	return out
}

// mockRunner answers without calling any model. Plan requests get a plan
// that gives every listed agent the whole task; other prompts are echoed.
func mockRunner() Runner {
	return FuncRunner(func(ctx context.Context, req Request) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if strings.Contains(req.Prompt, PlanMarker) {
			var b strings.Builder
			b.WriteString(`{"assignments":[`)
			first := true
			for _, line := range strings.Split(req.Prompt, "\n") {
				name, ok := strings.CutPrefix(line, "- agent: ")
				if !ok {
					continue
				}
				if !first {
					b.WriteString(",")
				}
				first = false
				fmt.Fprintf(&b, `{"agent":%q,"instructions":"Handle your part of the task."}`, strings.TrimSpace(name))
			}
			b.WriteString(`]}`)
			return b.String(), nil
		}
		first := req.Prompt
		if i := strings.IndexByte(first, '\n'); i >= 0 {
			first = first[:i]
		}
		return "mock answer for: " + first, nil
	})
}

// PlanMarker appears in every planning prompt. The mock provider uses it to
// tell planning requests apart from work requests.
const PlanMarker = "## Team roster"
