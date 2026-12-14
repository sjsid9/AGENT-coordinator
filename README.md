# AGENT coordinator

An open-source toolkit for coordinating multiple AI agents: splitting work into tasks, routing them to agents, and collecting the results.

> **Status: early stage.** The project is just getting started and there is no usable release yet. The goals and roadmap below are plans, not shipped features. Feedback and ideas are welcome in [Issues](https://github.com/sjsid9/AGENT-coordinator/issues).

## Goals

- **Task orchestration**: break a larger goal into smaller tasks and hand each to the right agent.
- **Agent-agnostic**: work with different models and agent frameworks instead of locking into one.
- **Visibility**: make it easy to see what each agent is doing, what it produced, and where it got stuck.
- **Simple to run locally**: no heavy infrastructure needed to try it out.

## Roadmap

- [ ] Define the core concepts (agent, task, coordinator) and their interfaces
- [ ] First working prototype that runs two or more agents on one goal
- [ ] Pluggable adapters for different model providers
- [ ] Logging and a simple view of agent activity
- [ ] Documentation and examples

## Getting started

There is nothing to install yet. Watch or star the repository to follow progress, and see the roadmap above for what's planned.

## Contributing

Contributions of all kinds are welcome: ideas, design feedback, docs, and code. Please read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request, and follow the [Code of Conduct](CODE_OF_CONDUCT.md).

## Security

Please don't report security issues in public issues. See [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE) © 2026 Siddhant Jain
