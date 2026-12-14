package coordinator

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sjsid9/AGENT-coordinator/internal/agent"
	"github.com/sjsid9/AGENT-coordinator/internal/config"
)

func roleOrDefault(role string) string {
	if strings.TrimSpace(role) == "" {
		return "General-purpose software engineer."
	}
	return role
}

func planPrompt(lead config.Agent, workers []config.Agent, task string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are %s, the lead of a team of coding agents.\nYour role: %s\n\n", lead.Name, roleOrDefault(lead.Role))
	b.WriteString("Split the task below between your team. Give each agent the part that fits its role. ")
	b.WriteString("All agents work at the same time in the same working directory and cannot see each other's work, ")
	b.WriteString("so give each one self-contained instructions and never have two agents edit the same files. ")
	b.WriteString("Leave an agent out if it has nothing useful to do. Do not do the work yourself.\n\n")
	b.WriteString(agent.PlanMarker + "\n")
	for _, w := range workers {
		fmt.Fprintf(&b, "- agent: %s\n  role: %s\n", w.Name, oneLine(roleOrDefault(w.Role)))
	}
	fmt.Fprintf(&b, "\n## Task\n%s\n\n", task)
	b.WriteString("Reply with only a JSON object and no other text, in this shape:\n")
	b.WriteString(`{"assignments":[{"agent":"<name from the roster>","instructions":"<what this agent should do>"}]}`)
	b.WriteString("\n")
	return b.String()
}

func workPrompt(a config.Agent, task, instructions string, teamSize int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are %s, one member of a team of coding agents working together on a single task.\nYour role: %s\n\n", a.Name, roleOrDefault(a.Role))
	fmt.Fprintf(&b, "## Overall task\n%s\n\n", task)
	if instructions != "" && instructions != task {
		fmt.Fprintf(&b, "## Your assignment\n%s\n\n", instructions)
	}
	if teamSize > 1 {
		b.WriteString("Other agents are handling other parts at the same time. Stay within your assignment and your role. ")
	}
	b.WriteString("End with a short summary of what you did, the files you changed, and anything the rest of the team should know.\n")
	return b.String()
}

func mergePrompt(lead config.Agent, task string, runs []AgentRun) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are %s, the lead of a team of coding agents.\nYour role: %s\n\n", lead.Name, roleOrDefault(lead.Role))
	b.WriteString("Your team has finished working on the task below. Combine their results into one final answer, written as a single voice. ")
	b.WriteString("Resolve conflicts between them, keep what is correct, and say clearly what is still missing or failed. ")
	b.WriteString("Do not redo their work.\n\n")
	fmt.Fprintf(&b, "## Task\n%s\n\n## Results from the team\n", task)
	for _, r := range runs {
		fmt.Fprintf(&b, "\n### %s (%s) - %s\n", r.Agent, oneLine(roleOrDefault(r.Role)), r.Status)
		if r.Instructions != "" {
			fmt.Fprintf(&b, "Assignment: %s\n\n", oneLine(r.Instructions))
		}
		switch {
		case r.Error != "":
			fmt.Fprintf(&b, "Error: %s\n", r.Error)
		case r.Output != "":
			b.WriteString(r.Output + "\n")
		default:
			b.WriteString("(no output)\n")
		}
	}
	return b.String()
}

// joinResults is the final answer when there is no lead, or merging failed.
func joinResults(runs []AgentRun) string {
	var b strings.Builder
	for i, r := range runs {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "## %s (%s)\n\n", r.Agent, r.Status)
		if r.Error != "" {
			b.WriteString("Error: " + r.Error)
		} else {
			b.WriteString(r.Output)
		}
	}
	return b.String()
}

// parsePlan reads the lead's JSON plan, tolerating text or code fences
// around it, and keeps only assignments for known workers.
func parsePlan(out string, workers []config.Agent) ([]Assignment, error) {
	start := strings.Index(out, "{")
	end := strings.LastIndex(out, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("no JSON object in the lead's reply")
	}
	var p struct {
		Assignments []Assignment `json:"assignments"`
	}
	if err := json.Unmarshal([]byte(out[start:end+1]), &p); err != nil {
		return nil, fmt.Errorf("lead's plan is not valid JSON: %w", err)
	}
	known := map[string]bool{}
	for _, w := range workers {
		known[w.Name] = true
	}
	byAgent := map[string]int{}
	var plan []Assignment
	for _, a := range p.Assignments {
		a.Agent = strings.TrimSpace(a.Agent)
		a.Instructions = strings.TrimSpace(a.Instructions)
		if !known[a.Agent] || a.Instructions == "" {
			continue
		}
		if i, ok := byAgent[a.Agent]; ok {
			plan[i].Instructions += "\n\n" + a.Instructions
			continue
		}
		byAgent[a.Agent] = len(plan)
		plan = append(plan, a)
	}
	if len(plan) == 0 {
		return nil, fmt.Errorf("lead's plan assigned no work to any known agent")
	}
	return plan, nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
