# How the Herd mesh works

The mesh is opt-in sync between your own machines. This page explains how it keeps them up to
date, what it does when they disagree, and where it can still fall short. It describes the code
as it is, in `internal/mesh`, `internal/transport`, `internal/state` and `internal/drift`.

**Short answer:** yes, the nodes converge. Every node pulls from its listed peers every 30
seconds, and a change that arrives is passed on to the next node. A node that was asleep or cut
off catches up by itself when it returns. If two machines edit the same note body while apart,
nothing is lost. Both versions are kept for you to settle. The details and the limits are below.

- [The shape of it](#the-shape-of-it)
- [What syncs, and what doesn't](#what-syncs-and-what-doesnt)
- [A sync round](#a-sync-round)
- [How a change reaches a third machine](#how-a-change-reaches-a-third-machine)
- [Ordering without trusting clocks](#ordering-without-trusting-clocks)
- [Merging one item](#merging-one-item)
- [Conflicts](#conflicts)
- [Deletes](#deletes)
- [Nudges and repo reports](#nudges-and-repo-reports)
- [Transport and trust](#transport-and-trust)
- [Will the nodes stay up to date?](#will-the-nodes-stay-up-to-date)
- [Known limits](#known-limits)
- [Seeing it run](#seeing-it-run)

## The shape of it

There is no leader, no server and no central log. Each daemon serves its own changes over HTTP
and pulls from each peer in its config. Nobody pushes.

```mermaid
flowchart LR
    subgraph laptop
        L_files[("~/.herd/items<br/>Markdown files")]
        L_ledger[("state DB<br/>mesh ledger")]
        L_eng["mesh engine"]
        L_files <--> L_eng
        L_ledger <--> L_eng
    end
    subgraph devbox
        D_files[("~/.herd/items")]
        D_ledger[("state DB<br/>mesh ledger")]
        D_eng["mesh engine"]
        D_files <--> D_eng
        D_ledger <--> D_eng
    end
    subgraph homelab
        H_files[("~/.herd/items")]
        H_ledger[("state DB<br/>mesh ledger")]
        H_eng["mesh engine"]
        H_files <--> H_eng
        H_ledger <--> H_eng
    end

    L_eng -- "GET /mesh/v1/changes?after=N" --> D_eng
    L_eng -- "GET /mesh/v1/state" --> D_eng
    D_eng -- pull --> H_eng
    H_eng -- pull --> L_eng
    D_eng -- pull --> L_eng
    H_eng -- pull --> D_eng
    L_eng -- pull --> H_eng
```

Each machine's config lists its peers (`mesh.peers`, a name and an address each). The mesh does
not discover peers. Whoever you list is who you sync with.

Each daemon has two jobs, both in `mesh.Engine`:

| Job | Code | What it does |
| --- | --- | --- |
| **Serve** | `Handler()` | Answers `GET /mesh/v1/changes` and `GET /mesh/v1/state` |
| **Pull** | `Run()` → `Round()` → `syncPeer()` | Every `Every` (30 s by default), asks every peer what's new |

## What syncs, and what doesn't

| Thing | Path | How |
| --- | --- | --- |
| Items in `~/.herd/items` (captures, free notes, auto-recorded tasks, tasks with no repo) | the mesh | Pull-based, per item, as described below |
| Nudge and snooze marks | the mesh | Merged field by field, later value wins |
| Repo state reports (branch heads, unpushed counts) | the mesh | Replaced each round. Read-only, used by `herd drift` |
| Items in a repo's `.herd/plans` and `.herd/notes` | **Git** | The mesh never touches them |
| Machine config `~/.herd/config.yaml` | **nowhere** | Each machine keeps its own |

The engine is given an `fsstore.Dir` for `~/.herd/items` and nothing else, so it can't reach
a watched repo even by mistake. That is how the "Herd never changes your work" rule holds here.

## A sync round

`Round()` runs on a timer. It first notes local changes, then pulls from each peer in turn.

```mermaid
sequenceDiagram
    autonumber
    participant A as Machine A (puller)
    participant L as A's ledger
    participant B as Machine B (server)

    Note over A: timer fires (every 30 s)
    A->>A: scan(): compare ~/.herd/items to the ledger
    A->>L: new stamp for each changed or deleted item
    loop each peer, until More == false
        A->>L: read cursor for B
        A->>B: GET /mesh/v1/changes?after=cursor
        B->>B: scan() its own files, then read ledger rows with seq > cursor
        B-->>A: up to 200 items (id, stamp, base, seen, file) + next + more
        loop each item
            A->>A: apply(): merge (see below)
        end
        A->>L: save cursor = next
    end
    A->>B: GET /mesh/v1/state
    B-->>A: nudge marks + repo report
    A->>L: merge nudge marks, store B's report
    A->>L: record OKAt, or the error and when
```

Things worth noticing:

- **The cursor is per peer.** A keeps the last sequence number it saw from B. Only changes
  after that are fetched, so a round with nothing new is two small requests.
- **Pages are 200 items.** A big backlog streams over several requests.
- **The cursor is saved after each page.** A crash mid-sync resumes from the last whole page.
  Applying an item twice does nothing, because the merge is idempotent.
- **The server scans before it answers.** `serveChanges` calls `scan()` first, so an edit you
  made one second ago is served even if its own timer hasn't fired.
- **A peer that is down only costs that peer.** The error is logged and kept as that
  peer's status (`Engine.Peers`), and the round moves on to the next peer.
- **Connections last one round.** `CloseIdleConnections` runs at the end, so a peer that
  vanished is noticed by the next dial, not hidden by a stale pooled connection.

### How edits are noticed

Herd users edit Markdown files directly, so the mesh has to detect edits. `scan()` hashes each
item file and compares it with the checksum in the ledger.

```mermaid
flowchart TD
    A["scan(): for each file in ~/.herd/items"] --> B{"In the ledger,<br/>not Gone,<br/>checksum equal?"}
    B -- yes --> Z[skip]
    B -- no --> C["new HLC stamp<br/>update Sum, keep Base and Seen<br/>assign next seq"]
    A --> D["for each ledger row not Gone<br/>whose file is missing"]
    D --> E["write tombstone: Gone = true<br/>new stamp, new seq"]
```

Each ledger row (`state.MeshRecord`) holds:

| Field | Meaning |
| --- | --- |
| `Stamp` | Hybrid logical clock reading of the last change |
| `Sum` | Checksum of the whole file as last seen |
| `Base` | Checksum of the **body** both sides last agreed on |
| `Seen` | Checksums of up to 64 bodies this copy descends from |
| `Other`, `OtherFrom` | A body set aside by a conflict, and the machine it came from |
| `Gone` | Tombstone: the item was deleted |
| `Seq` | Local, always-rising change number, which is what peers use as a cursor |

## How a change reaches a third machine

The cursor is a number from the **serving** machine's own ledger. When A applies a change from B,
it writes it with a new, higher local `seq`. That means C can later pull it from A without ever
talking to B.

```mermaid
sequenceDiagram
    participant L as laptop
    participant D as devbox
    participant H as homelab

    Note over L: you add a note
    L->>L: scan: stamp T1, seq 7
    D->>L: pull after=6
    L-->>D: note (T1)
    D->>D: write file, ledger seq 12
    H->>D: pull after=11
    D-->>H: note (T1)
    H->>H: write file, ledger seq 3
    Note over L,H: homelab never spoke to laptop. The change still arrived.
```

So the peer graph doesn't have to be a full mesh. A chain `laptop ↔ devbox ↔ homelab` converges
too. It just takes about one interval per hop. The one requirement is that the graph is
connected. With full peer lists, any one failed link is routed around.

## Ordering without trusting clocks

Wall clocks on different machines disagree. Herd uses a **hybrid logical clock** (`hlc.go`).

```text
stamp = 0001765857180000 . 00000 . laptop
        └─ wall ms ─────┘   └count┘ └ node (tie-break)
```

- Stamps are fixed-width strings, so ordinary string comparison orders them.
- `Now()` never goes backwards on one machine. If the wall clock hasn't moved, the counter rises.
- `Observe(stamp)` pulls the local clock forward to any stamp it has seen from elsewhere. A
  machine whose clock runs slow still stamps its next edit later than anything it has received.
- On start-up the clock is caught up from the ledger, so a restart or a clock set back never
  re-issues an old stamp.
- The node name breaks exact ties, so two machines always agree on which stamp is bigger.

## Merging one item

`apply()` handles one incoming item. Front matter (title, state and so on) and the body are
decided separately.

- **Front matter:** whole-item last-writer-wins. The copy with the larger stamp keeps its front
  matter. This is per item, not per field.
- **Body:** decided by lineage (`mergeBody`), which is what keeps edits from vanishing.

```mermaid
flowchart TD
    S([incoming item, item exists locally]) --> G{"remote is a tombstone?"}
    G -- yes --> DEL[see Deletes]
    G -- no --> E{"bodies identical?"}
    E -- yes --> SAME["keep body<br/>front matter: larger stamp wins"]
    E -- no --> R{"does the remote copy<br/>descend from our body?<br/>(our checksum in its Base or Seen)"}
    R -- yes --> TR["take the remote body<br/>it already includes ours"]
    R -- no --> L{"do we descend from<br/>the remote body?"}
    L -- yes --> TL["keep our body<br/>they are just behind"]
    L -- no --> C["CONFLICT<br/>both edited while apart"]
    C --> W["later stamp's body wins the file<br/>the other is kept in Other"]
```

Why track lineage (`Seen`) instead of just comparing stamps? Take three machines. A and B
both edit, then A's merge reaches C, and later B's older edit arrives at C by a different
route. If C only compared stamps, it could call that a fresh conflict, or drop an edit. Because
each copy remembers the bodies it descends from, C can tell "this is an ancestor of what I
have" from "this is a genuinely concurrent edit". An older design that kept one agreed body per
machine wasn't enough, and the decision log in `HERD-PLAN.md` says so.

The lineage list is capped at 64. The comment in `merge.go` states the safe failure: forgetting
an ancestor "can only turn a merge into a conflict, never lose an edit".

## Conflicts

A conflict only happens when **the body** was edited on two machines with neither seeing the
other's edit first. Both machines reach the same answer, because the merge depends only on the
two versions and their stamps, so it doesn't matter which one pulls first.

```mermaid
sequenceDiagram
    participant L as laptop
    participant D as devbox

    Note over L,D: both hold body "v0"
    Note over L,D: network partition
    L->>L: edit to "database first"  (stamp T5)
    D->>D: edit to "queue first"     (stamp T7)
    Note over L,D: partition heals, next round
    L->>D: pull
    D->>L: pull
    Note over L,D: both machines now hold:<br/>file body = "queue first" (later stamp)<br/>Other = "database first", from laptop
    Note over L,D: herd mesh conflicts lists it on every machine
    L->>L: herd mesh resolve REF keep
    L->>D: next pull: new stamp, Other cleared, lineage includes both bodies
    Note over L,D: devbox takes the settled body. The conflict clears everywhere.
```

- `herd mesh conflicts` lists items with a set-aside body. `herd mesh resolve` settles one with
  the body you pick or merge.
- `Resolve` adds the winner **and** the set-aside body to the lineage, so the resolution
  descends from both and wins everywhere, with no new conflict.
- This is tested end to end in `TestEditsOnBothSidesOfAPartitionBecomeAConflict`.

## Deletes

A delete is a tombstone (`Gone`) with its own stamp, so it travels like any other change.

| Situation | Outcome |
| --- | --- |
| Remote deleted, local unchanged since last agreed body | Local file removed, tombstone recorded |
| Remote deleted, local **edited** | **The edit lives on.** The item gets a new stamp and spreads back |
| Remote sends an item we deleted, and it's no newer than our tombstone, and its body wasn't edited | Ignored. The delete holds |
| Remote sends an item we deleted, with an edited body | The item comes back |

In short, an edit outlives a delete. The cost is that tombstones are kept in the ledger and not
cleaned up.

## Nudges and repo reports

These use `GET /mesh/v1/state`, not the item log.

- **Nudge marks** (`snoozed_until`, `dismissed_at`) merge by keeping the **later value of each
  field** (`MergeNudge`, a SQL `MAX`). This is commutative, associative and idempotent, so the order
  and number of syncs can't change the result. Answer a nudge on devbox and the laptop stops
  asking at its next pull.
- **Repo reports** are a JSON snapshot each machine builds with read-only `git`: remotes, paths,
  up to 50 branches with their recent heads and unpushed counts. They aren't merged. Each is
  stored as that peer's latest report.

```mermaid
flowchart LR
    R1["laptop report"] --> F
    R2["devbox report"] --> F
    R3["homelab report"] --> F
    F["drift.Find()<br/>pure function"] --> K["match repos by normalised remote URL<br/>(or path if no remote)"]
    K --> Q{"one machine only?"}
    Q -- yes --> N[no warning]
    Q -- no --> A{"does one copy's recent history<br/>hold every other copy's head?"}
    A -- yes --> AH["in sync, or 'X is ahead by N'"]
    A -- no --> DV["diverged"]
    AH --> W["warning in herd drift, web UI, TUI, recap"]
    DV --> W
```

`drift` looks back only `Recent` commits per branch. A copy further behind than that shows as
diverged, so it errs on the side of raising a warning.

## Transport and trust

The mesh carries plain HTTP, over a `contract.Transport` (`Listen`, `Dial`, `Peers`). Herd adds
no encryption of its own. You pick the layer that provides it.

```mermaid
flowchart TB
    E["mesh.Engine<br/>HTTP client and server"] --> T{{"transport (config: mesh.transport)"}}
    T -- "mtls (default)" --> M["TLS 1.3, both sides present certs<br/>signed by your mesh CA<br/>dialled peer must hold that peer's name"]
    T -- "plain" --> P["bare TCP<br/>ONLY over WireGuard or Tailscale"]
    M --> NET((network))
    P --> WG["WireGuard / Tailscale tunnel"] --> NET
```

**mTLS without a tailnet:** a small private CA (ed25519, TLS 1.3, certificates last a year)
lives in `~/.herd/mesh`. You copy files between your own machines yourself. There is no
enrolment server.

```mermaid
sequenceDiagram
    participant A as laptop (has the CA)
    participant F as a folder you copy over
    participant B as new machine
    A->>A: herd mesh init laptop (makes CA and cert)
    A->>F: herd mesh invite devbox DIR (devbox cert + key + CA cert, never the CA key)
    F->>B: scp / USB stick
    B->>B: herd mesh join DIR (installs cert)
    Note over A,B: each side now verifies the other against the CA, so a machine from another mesh is refused
```

On dialling a listed peer, the client checks that the certificate belongs to the CA **and**
that its name matches that peer's configured name (`verify()` in `transport.go`). This matters
because peers are reached by IP address, not DNS, so there's no host name to check.

## Will the nodes stay up to date?

Here's what the design guarantees and what it relies on.

**Convergence holds when:**

1. The peer graph is connected, in either direction. Every machine pulls from its listed peers,
   and changes are re-served after being applied.
2. Each machine is up and reachable sometimes. Machines don't need to be up together. A machine
   that was off has a cursor and picks up where it left off, which `TestARestartedNodeCatchesUp`
   covers.
3. The merge is deterministic. Both sides compute the same result from the same two versions,
   so more rounds can only settle things, never flip them back and forth.

**What "up to date" means in time:** expect about the interval per hop, so roughly 30 seconds
between directly listed machines. Longer if the topology is a chain. It's eventual consistency,
not instant. There is no push, so two people can look at different states for up to one
interval.

**What you may see instead of silent loss:** a conflict card. Concurrent body edits give
you both versions to choose from. Front-matter conflicts don't raise a card; the later
stamp wins the whole front matter for that item.

## Known limits

Read these as things to know, and as candidate work, not as claims about bugs.

1. **Front matter is last-writer-wins for the whole item.** If you change the state on one
   machine and the title on another while apart, one of the changes is lost. The plan defers
   field-level merging until someone needs it.
2. **Peers are static.** There's no discovery. A machine you forget to list never syncs, and the
   chain topology is a decision you make.
3. **No push, so latency is the polling interval.** Raise or lower `mesh.interval`.
4. **Cursors are sequence numbers with no epoch.** The cursor is a position in the serving
   machine's ledger. If a peer's state database were wiped or restored from an old backup, its
   sequence would restart lower than the cursors others hold, and a puller could skip changes
   until it passed the old number. I haven't found anything in the code that detects this, and I
   haven't tested it. Treat it as a reasonable thing to add a test for, with an epoch id or a
   "cursor is ahead of me, start over" rule as the fix.
5. **Tombstones are kept forever.** This is the price of deletes that can't be undone by a
   machine that was away.
6. **Lineage is capped at 64 bodies.** Past that, an old ancestor can show as a conflict. It
   can't lose an edit.
7. **Clock skew can pick the "wrong" conflict winner.** The HLC keeps causality right, but for
   concurrent edits the later stamp wins by wall time. Nothing is lost, as the other body is kept.
8. **Repo reports are snapshots.** They show what a machine last reported, not live state.

## Seeing it run

The Docker test mesh builds three nodes (`laptop`, `devbox`, `homelab`), a bare Git remote and a
certificate maker. It uses Herd's own `mesh init`, `invite` and `join`.

```bash
task test:e2e                 # run the end-to-end scenarios over mTLS
task test:e2e:wireguard       # the same over a WireGuard tunnel
task mesh:up                  # leave the fleet running to poke at
task mesh:partition           # cut a node off the network
task mesh:logs                # follow every node's logs
task mesh:down
```

| Scenario | Test |
| --- | --- |
| An item added on one node reaches every node | `TestAnItemAddedOnOneNodeReachesEveryNode` |
| A nudge answered on one node is answered on all | `TestANudgeAnsweredOnOneNodeIsAnsweredOnEvery` |
| The same repo on three machines is detected | `TestTheSameRepoOnThreeMachines` |
| Edits on both sides of a partition become a conflict, then resolve | `TestEditsOnBothSidesOfAPartitionBecomeAConflict` |
| A restarted node catches up | `TestARestartedNodeCatchesUp` |

Source: `internal/mesh/` (`engine.go`, `hlc.go`, `merge.go`), `internal/transport/`,
`internal/state/mesh.go`, `internal/drift/`, `test/e2e/`, `test/mesh/`.
