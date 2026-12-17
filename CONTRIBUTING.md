# Contributing to Herd

Thanks for stopping by. Whether you're fixing a typo or writing a plugin, you're welcome here.

Herd is in pre-release. [HERD-PLAN.md](HERD-PLAN.md) describes the design and tracks what's built.

## Setup

You need **Go 1.26** and **[Task](https://taskfile.dev)**. Docker is only needed for mesh tests.

```bash
task setup
```

```bash
task check
```

Or open the repo in the dev container (`.devcontainer/`) and skip the installs.

`task --list` shows every command.

## How we work

**Test first.** Every change starts with a failing test written from the story's acceptance
criteria. Then make it pass, then tidy up. Pull requests that add behaviour without a test
that would catch it breaking won't be merged.

**Time is injected.** Anything that depends on time takes a `clock.Clock`. Tests use a fake
clock and move it forward instantly, so there's no sleeping in tests and no flaky timing.

**Test layers:**

| Layer | Command | Needs |
| --- | --- | --- |
| Unit | `task test:unit` | Nothing. Runs in seconds |
| Integration | `task test:integration` | Git |
| Fuzz | `task test:fuzz` | Nothing |
| End-to-end mesh | `task test:e2e` | Docker |

**Hacking safely.** `task run -- <args>` uses a throwaway Herd home in `.dev/`, so working on
Herd never touches your own `~/.herd`.

**Style.** `task fmt` formats; `task lint` checks. British spelling in docs and messages.

## Pull requests

- Keep them small and about one thing.
- Run `task check` first. The git hooks from `task setup` do this before each push.
- Say which story from HERD-PLAN.md the change belongs to, if any.

## Releases

`task release:snapshot` builds the same archives as CI into `dist/` without publishing anything. CI uploads them and their SHA-256 checksums as the `herd-packages` artifact.

To publish, push a SemVer tag on a commit that has passed CI. For example, `v0.1.0-rc.1` publishes a GitHub pre-release; `v0.1.0` publishes a stable release that the one-line installer can pick up. The tag-triggered workflow uses the built-in GitHub token to upload the archives and checksums; no separate publishing secret is needed.

## Coding agents

Agents should read [AGENTS.md](AGENTS.md). It has the commands, rules and definition of done.

## Writing a plugin

A plugin is a Go program that implements one contract from `internal/contract` (Source,
Sink, NudgeType, HandoffTarget or Store) and calls `plugin.Serve` from `main`. The daemon
starts it and talks to it over JSON-RPC on its standard input and output.
[`examples/hello-sink`](examples/hello-sink/main.go) is a complete one in 40 lines.

1. Write the contract test first: `contracttest.Sink(t, ...)` (or the kit for your contract).
2. Implement the contract and call `plugin.Serve(yourValue)` in `main`.
3. Build it into the plugin folder: `go build -o ~/.herd/plugins/my-plugin ./path/to/it`.
4. `herd plugins describe my-plugin` shows what it says it is and the checksum to pin.
5. Enable it in `~/.herd/config.yaml` under `plugins.enabled`, with that checksum. Rebuilding
   changes the checksum, and Herd refuses the plugin until you update the pin.

Plugins live in this repository for now: the contracts are in `internal/` until the module
has a public import path.
