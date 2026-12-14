package agent

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCLIRunnerPromptArg(t *testing.T) {
	r := &CLIRunner{Command: "sh", Args: []string{"-c", `printf '%s' "$0"`, PromptPlaceholder}}
	out, err := r.Run(context.Background(), Request{Prompt: "hello world"})
	if err != nil || out != "hello world" {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestCLIRunnerStdinWhenNoPlaceholder(t *testing.T) {
	r := &CLIRunner{Command: "cat"}
	out, err := r.Run(context.Background(), Request{Prompt: "from stdin"})
	if err != nil || out != "from stdin" {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestCLIRunnerOutputFile(t *testing.T) {
	r := &CLIRunner{Command: "sh", Args: []string{"-c", `echo noise; printf 'final answer' > "$0"`, OutputFilePlaceholder}}
	out, err := r.Run(context.Background(), Request{})
	if err != nil || out != "final answer" {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestCLIRunnerWorkDir(t *testing.T) {
	dir := t.TempDir()
	r := &CLIRunner{Command: "pwd"}
	out, err := r.Run(context.Background(), Request{WorkDir: dir})
	if err != nil || !strings.HasSuffix(out, dir[strings.LastIndex(dir, "/"):]) {
		t.Fatalf("got %q, %v; want suffix of %q", out, err, dir)
	}
}

func TestCLIRunnerFailureIncludesStderr(t *testing.T) {
	r := &CLIRunner{Command: "sh", Args: []string{"-c", "echo boom >&2; exit 3"}}
	_, err := r.Run(context.Background(), Request{})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("want error mentioning stderr, got %v", err)
	}
}

func TestCLIRunnerFailureFallsBackToStdout(t *testing.T) {
	r := &CLIRunner{Command: "sh", Args: []string{"-c", "echo 'session expired'; exit 1"}}
	_, err := r.Run(context.Background(), Request{})
	if err == nil || !strings.Contains(err.Error(), "session expired") {
		t.Fatalf("want error mentioning stdout, got %v", err)
	}
}

func TestCLIRunnerCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	r := &CLIRunner{Command: "sh", Args: []string{"-c", "sleep 30"}}
	start := time.Now()
	_, err := r.Run(ctx, Request{})
	if err == nil {
		t.Fatal("want error after timeout")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("took %s to stop", time.Since(start))
	}
}

func TestCLIRunnerMissingCommand(t *testing.T) {
	r := &CLIRunner{Command: "definitely-not-a-real-agent-cli"}
	if _, err := r.Run(context.Background(), Request{}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("got %v", err)
	}
}

func TestInsertBeforePrompt(t *testing.T) {
	got := insertBeforePrompt([]string{"-p", PromptPlaceholder}, []string{"--model", "x"})
	want := []string{"-p", "--model", "x", PromptPlaceholder}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	got = insertBeforePrompt([]string{"-p"}, []string{"--model", "x"})
	want = []string{"-p", "--model", "x"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestNewRunnerUnknownProvider(t *testing.T) {
	if _, err := NewRunner(DefaultProviders(), "nope", nil); err == nil {
		t.Fatal("want error")
	}
}
