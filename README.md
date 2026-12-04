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

M0 (foundation) is complete, including the storage prototype. M1 (core version control) is in progress: the commands are being built, and nothing is usable yet beyond `erga version`. see the [roadmap](docs/ROADMAP.md).

## documentation

- [vision](docs/VISION.md): why erga exists and what it is not.
- [roadmap](docs/ROADMAP.md): milestones and acceptance criteria.
- [architecture](docs/ARCHITECTURE.md): components and data flow.
- [specifications](spec/): [core concepts](spec/CORE.md), [CLI](spec/CLI.md), [task capsule](spec/CAPSULE.md), [agent integration](spec/AGENT.md).
- [decisions](docs/adr/): architecture decision records.
- [threat model](docs/THREAT_MODEL.md).

## development

```sh
make check   # format check, vet, tests, lint
make build   # builds bin/erga
```

see [CONTRIBUTING.md](CONTRIBUTING.md) and [AGENTS.md](AGENTS.md).