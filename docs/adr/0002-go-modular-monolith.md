# ADR-0002: Go modular monolith

- status: accepted
- date: 2026-12-03

## context

erga is a command-line tool that must be easy to install on developer machines and servers, start fast, and run without a service. almost all of its code will be written by AI agents, so the language should let agents iterate quickly and let a human review the result.

## options

1. **Go.** a small language with one formatting style, fast compilation, static single-file binaries, simple cross-compilation, and a strong standard library for files, JSON, archives, and processes. many comparable infrastructure tools are written in Go (Docker, Helm, Terraform, the GitHub CLI).
2. **Rust.** stronger compile-time guarantees and performance, but slower compilation and a steeper ownership model make agent iteration slower and review harder. erga's bottleneck is not CPU.
3. **TypeScript.** closest to several agent SDKs, but distribution requires a runtime or bundling, and the result is less natural for an infrastructure tool.

for the shape of the system:

1. **modular monolith:** one binary, components separated by packages and interfaces.
2. **separate services:** components communicate over a network. this adds deployment and failure modes without a current need.

## decision

erga is written in Go, as a modular monolith: a single binary with components in separate packages under `internal/`, communicating through Go interfaces. components must not be split into services without a new ADR that demonstrates the need.

## consequences

- installation is a single binary download or `go install`.
- package boundaries (see [ARCHITECTURE.md](../ARCHITECTURE.md)) must be enforced in review, because the compiler only prevents import cycles, not layering violations.
- a hosted registry (M7), if built, is a separate program and repository and may make different choices.
