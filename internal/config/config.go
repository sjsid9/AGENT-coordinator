// Package config loads the team definition: which agents exist, which CLI
// each one runs, and the role each one plays.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sjsid9/AGENT-coordinator/internal/agent"
)

// Duration is a time.Duration that reads from JSON strings like "15m".
type Duration time.Duration

// UnmarshalJSON implements json.Unmarshaler.
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("duration must be a string like \"10m\": %w", err)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

// MarshalJSON implements json.Marshaler.
func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(time.Duration(d).String()) }

// Agent is one member of the team.
type Agent struct {
	// Name identifies the agent in plans, results and API requests.
	Name string `json:"name"`
	// Provider is "claude", "codex", "cursor", "mock", or a custom provider.
	Provider string `json:"provider"`
	// Role is the agent's standing instructions: who it is and what it owns.
	Role string `json:"role"`
	// Args are extra CLI flags for this agent only, e.g. ["--model", "o3"].
	Args []string `json:"args,omitempty"`
	// WorkDir overrides the team's working directory for this agent.
	WorkDir string `json:"workdir,omitempty"`
}

// Config is the whole server configuration.
type Config struct {
	// Listen is the HTTP address. Defaults to 127.0.0.1:8080.
	Listen string `json:"listen,omitempty"`
	// WorkDir is the directory agents run in. Defaults to the current directory.
	WorkDir string `json:"workdir,omitempty"`
	// Lead names the agent that plans the work and merges the results.
	// Leave empty to give every agent the whole task and concatenate answers.
	Lead string `json:"lead,omitempty"`
	// MaxParallel caps how many agents run at once. Defaults to 4.
	MaxParallel int `json:"max_parallel,omitempty"`
	// AgentTimeout limits each single agent call. Defaults to 20m.
	AgentTimeout Duration `json:"agent_timeout,omitempty"`
	// Agents is the team.
	Agents []Agent `json:"agents"`
	// Providers adds custom providers or overrides the built-in ones.
	Providers map[string]agent.Provider `json:"providers,omitempty"`
}

// Load reads and validates a config file.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.WorkDir != "" && !filepath.IsAbs(c.WorkDir) {
		// Relative workdirs are relative to the config file.
		c.WorkDir = filepath.Join(filepath.Dir(path), c.WorkDir)
	}
	for i, a := range c.Agents {
		if a.WorkDir != "" && !filepath.IsAbs(a.WorkDir) {
			c.Agents[i].WorkDir = filepath.Join(filepath.Dir(path), a.WorkDir)
		}
	}
	if err := c.Normalize(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

// Normalize fills in defaults and checks the config is usable.
func (c *Config) Normalize() error {
	if c.Listen == "" {
		c.Listen = "127.0.0.1:8080"
	}
	if c.WorkDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		c.WorkDir = wd
	}
	if c.MaxParallel <= 0 {
		c.MaxParallel = 4
	}
	if c.AgentTimeout <= 0 {
		c.AgentTimeout = Duration(20 * time.Minute)
	}
	merged := agent.DefaultProviders()
	for name, p := range c.Providers {
		merged[name] = p
	}
	c.Providers = merged

	if len(c.Agents) == 0 {
		return errors.New("config has no agents")
	}
	seen := map[string]bool{}
	for i, a := range c.Agents {
		if a.Name == "" {
			return fmt.Errorf("agent #%d has no name", i+1)
		}
		if seen[a.Name] {
			return fmt.Errorf("agent name %q is used twice", a.Name)
		}
		seen[a.Name] = true
		if a.Provider == "" {
			return fmt.Errorf("agent %q has no provider", a.Name)
		}
		if _, err := agent.NewRunner(c.Providers, a.Provider, a.Args); err != nil {
			return fmt.Errorf("agent %q: %w", a.Name, err)
		}
	}
	if c.Lead != "" && !seen[c.Lead] {
		return fmt.Errorf("lead %q is not one of the agents", c.Lead)
	}
	return nil
}

// Find returns the agent with the given name.
func (c *Config) Find(name string) (Agent, bool) {
	for _, a := range c.Agents {
		if a.Name == name {
			return a, true
		}
	}
	return Agent{}, false
}
