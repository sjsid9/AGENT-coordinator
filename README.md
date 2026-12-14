# AGENT coordinator

Run a team of coding agents (**Claude Code**, **OpenAI Codex** and **Cursor**) as one. Give each agent a role, send the team a task, and get back a single answer.

> **Status: early stage.** The core server works and is covered by tests, but the API may still change.

## How it works

```
                 ┌──────────────┐
   task ───────▶ │  lead agent  │  1. plans: splits the task by role
                 └──────┬───────┘
          ┌─────────────┼─────────────┐
          ▼             ▼             ▼
   ┌────────────┐ ┌────────────┐ ┌────────────┐
   │ implementer│ │   tester   │ │  reviewer  │  2. fan out: run in parallel
   │  (codex)   │ │  (claude)  │ │  (cursor)  │
   └─────┬──────┘ └─────┬──────┘ └─────┬──────┘
          └─────────────┼─────────────┘
                 ┌──────▼───────┐
                 │  lead agent  │  3. merges: one final answer
                 └──────────────┘
```

1. **Plan.** The lead agent reads the task and the team roster, and gives each agent self-contained instructions that fit its role. If the plan can't be used, every agent gets the whole task instead.
2. **Fan out.** Each assigned agent runs at the same time as a headless CLI process in the working directory, with its role and assignment in the prompt.
3. **Merge.** The lead combines everyone's results into one answer, resolving conflicts and calling out anything that failed.

Without a lead, every agent gets the whole task and the answers are returned side by side.

## Requirements

- Go 1.22 or later
- At least one agent CLI, installed and logged in:
  - [Claude Code](https://docs.claude.com/en/docs/claude-code): `claude`
  - [Codex CLI](https://github.com/openai/codex): `codex` (run `codex login` first)
  - [Cursor CLI](https://docs.cursor.com/en/cli/overview): `cursor-agent`

## Quick start

```bash
git clone https://github.com/sjsid9/AGENT-coordinator.git
cd AGENT-coordinator
go build -o coordinator ./cmd/coordinator
```

Try it without any agent CLI, using the built-in `mock` provider:

```bash
./coordinator -config examples/mock-team.json run "build a todo app"
```

Run one real task from the command line:

```bash
./coordinator -config examples/team.json -workdir ~/code/my-project run "add input validation to the signup form"
```

Or start the server:

```bash
./coordinator -config examples/team.json -workdir ~/code/my-project serve
```

## Team config

A team is a JSON file. See [examples/team.json](examples/team.json).

```json
{
  "listen": "127.0.0.1:8080",
  "workdir": "..",
  "lead": "architect",
  "max_parallel": 3,
  "agent_timeout": "20m",
  "agents": [
    { "name": "architect",   "provider": "claude", "role": "Tech lead. Splits the work and merges results." },
    { "name": "implementer", "provider": "codex",  "role": "Writes the production code.", "args": ["--sandbox", "workspace-write"] },
    { "name": "reviewer",    "provider": "cursor", "role": "Reviews code. Does not edit files." }
  ]
}
```

| Field | Meaning |
| --- | --- |
| `listen` | HTTP address. Default `127.0.0.1:8080`. |
| `workdir` | Directory the agents work in. Relative paths are relative to the config file. Default: the current directory. |
| `lead` | Agent that plans and merges. Leave out to run without a lead. |
| `max_parallel` | Most agents running at once. Default 4. |
| `agent_timeout` | Time limit for each agent call. Default `20m`. |
| `agents[].name` | Unique name used in plans and the API. |
| `agents[].provider` | `claude`, `codex`, `cursor`, `mock`, or a custom provider. |
| `agents[].role` | The agent's standing instructions: who it is and what it owns. |
| `agents[].args` | Extra CLI flags for this agent, such as `["--model", "o3"]`. |
| `agents[].workdir` | Per-agent working directory. |
| `providers` | Add or override providers (see below). |

### Providers

Built-in providers run each CLI headless and capture only its final answer:

| Provider | Command |
| --- | --- |
| `claude` | `claude -p --output-format text {prompt}` |
| `codex` | `codex exec --skip-git-repo-check --color never -o {output_file} {prompt}` |
| `cursor` | `cursor-agent -p --output-format text {prompt}` |

`{prompt}` is replaced with the prompt. If an argument contains `{output_file}`, the answer is read from that file instead of stdout. If there is no `{prompt}`, the prompt is sent on stdin. Add your own agent CLI, or change a built-in one, under `providers`:

```json
"providers": {
  "aider": { "command": "aider", "args": ["--yes", "--message", "{prompt}"] }
}
```

**Permissions:** each CLI keeps its own permission and sandbox settings. By default they won't edit files without approval, which headless runs can't give. To let an agent edit, pass its own flag in `args`, for example `["--permission-mode", "acceptEdits"]` for Claude Code or `["--sandbox", "workspace-write"]` for Codex. Only do this in a directory you are happy for agents to change.

## HTTP API

| Method and path | What it does |
| --- | --- |
| `GET /healthz` | Health check. |
| `GET /v1/agents` | List the team. |
| `POST /v1/tasks` | Start a task. Returns `202` at once, or `200` with the result when `"wait": true`. |
| `GET /v1/tasks` | List tasks, newest first. |
| `GET /v1/tasks/{id}` | Get a task. Add `?wait=60s` to wait until it finishes. |
| `POST /v1/tasks/{id}/cancel` | Stop a task and its agent processes. |

```bash
curl -s localhost:8080/v1/tasks -d '{
  "task": "add rate limiting to the login endpoint",
  "agents": ["architect", "implementer", "reviewer"],
  "wait": true
}'
```

Request fields: `task` (required), `agents` (subset of the team), `lead` (override, or `""` for none), `workdir` (override), `wait`.

A task reports its `status` (`queued`, `planning`, `running`, `merging`, `done`, `failed`, `cancelled`), the lead's `plan`, each agent's `status`, `output`, `error` and `duration_ms`, and the merged `final` answer.

### Security

Agents run with your user's permissions in the working directory. The server listens on `127.0.0.1` by default. To listen on any other address you must set `COORDINATOR_TOKEN`; every `/v1` request then needs `Authorization: Bearer <token>`.

## Development

```bash
go test -race ./...
```

Tests use fake agents and need no CLI or network access.

## Roadmap

- [x] Core concepts: agents, roles, lead, tasks
- [x] Plan, fan out and merge across Claude Code, Codex and Cursor
- [x] HTTP API and one-shot CLI
- [ ] Stream agent output live (server-sent events)
- [ ] Run each agent in its own git worktree so parallel edits never collide
- [ ] Multi-round work: the lead can send follow-up tasks after reviewing results
- [ ] Persist tasks across restarts

## Contributing

Contributions of all kinds are welcome: ideas, design feedback, docs, and code. Please read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request, and follow the [Code of Conduct](CODE_OF_CONDUCT.md).

## Security reports

Please don't report security issues in public issues. See [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE) © 2026 Siddhant Jain
