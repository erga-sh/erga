# erga

<center>

![erga](docs/assets/banner.png)

<b>git versions code.
erga versions work.</b>
</center>

---

erga is an open-source, local-first, agent-agnostic version control system for agentic work.

capture, version, share, and resume work across AI agents, models, and execution environments.

## status

the foundation milestone (M0) is complete. the core version control commands (M1) let you initialize a task, stage and commit task files, and inspect local history and diffs. see the [roadmap](docs/ROADMAP.md#m1-core-version-control) for the M1 acceptance evidence.

see the [user guide](docs/GUIDE.md) to try the commands.

## documentation

- [user guide](docs/GUIDE.md): using erga today, from `init` to handing a task to another agent.
- [vision](docs/VISION.md): why erga exists and what it is not.
- [workflows](docs/WORKFLOWS.md): target user journey, agent integration, storage boundaries, portable handoffs, and domain relationships.
- [roadmap](docs/ROADMAP.md): milestones and acceptance criteria.
- [architecture](docs/ARCHITECTURE.md): components and data flow.
- [specifications](spec/): [core concepts](spec/CORE.md), [CLI](spec/CLI.md), [task capsule](spec/CAPSULE.md), [redaction](spec/REDACTION.md), [agent integration](spec/AGENT.md).
- [decisions](docs/adr/): architecture decision records.
- [threat model](docs/THREAT_MODEL.md).

## development

```sh
make check   # format check, vet, tests, lint
make build   # builds bin/erga
```

see [CONTRIBUTING.md](CONTRIBUTING.md) and [AGENTS.md](AGENTS.md).

## license

MIT, see LICENSE.
