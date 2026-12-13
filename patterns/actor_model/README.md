# Actor Model

An actor system out of plain F-Mesh, with no extra machinery. It keeps the actor model's one hard
rule: **an actor's state is changed only by the actor itself, in response to a message**.

Three bank accounts (`alice` 100, `bob` 50, `carol` 20), a `teller` that runs transfers as a
conversation, and a `supervisor` that restarts an account that crashed. The outside world talks to
the system through the `router` (in) and the `outbox` (out) only.

```
Run 1: transfers, a freeze and a corrupted message
  supervisor restarting       bob: component returned an error: deposit: signal payload is string, not int
  teller     transfer done    t1: 30 from alice to bob
  teller     transfer failed  t2: 500 from bob to alice: insufficient funds
  teller     transfer failed  t3: 10 from carol to alice: account frozen
(9 cycles)

Run 2: ask every account and the supervisor for a snapshot
  alice      snapshot         balance 70, open
  bob        snapshot         balance 80, open
  carol      snapshot         balance 20, frozen
  supervisor snapshot         restarts map[bob:1]
(5 cycles)
```

Bob crashes on a deposit of `"a lot"` in cycle 2, the supervisor's `restart` reaches him in
cycle 6 and resets him to his opening 50, and the 30 from `t1` lands in cycle 8: 80.

## Mapping

| Actor concept | In the mesh |
|---|---|
| Actor | A component with one `mailbox` input and one `out` output (`newActor` in `actor.go`) |
| Address | The component name |
| Message | A signal; `to`, `from` and `type` in metadata, the payload is the body |
| Mailbox | The input port: FIFO, drained once per activation, so one activation handles one batch of messages, in arrival order |
| Behaviour | A table of handlers by message `type` |
| State | `this.State()`, touched only by handlers, inside the activation function |
| `send` | Put a signal on `out`; the `router` forwards it to the mailbox named in `to` |
| `ask` / reply | `reply_to` and `corr` metadata; the reply goes back through the router the same way |
| `become` | A `behaviour` key in state that picks the handler table for the next message (`carol` goes `open` → `frozen`) |
| Supervision | An `AfterActivation` hook on each account turns a failure into a `failed` message to the `supervisor`, which answers with `restart`; the mesh runs with `IgnoreAll`, so one actor's failure does not stop the system |

## Constraints, shown rather than hidden

- **Spawn is static.** The structure of a mesh is locked while it runs, so the actor set is built
  before `Run`. Spawning on demand means a pool of pre-created actors, or changing the mesh
  between runs.
- **A hop through the router takes two cycles**: one for the sender's activation, one for the
  router's. An ask to an account and its answer to the outbox take 5 cycles (router, account,
  router, outbox, one idle cycle). Actor frameworks hide this latency; here it is visible.
- **Nothing outside an actor reads or writes its state.** The driver and the tests see actors
  only through messages: an `inspect` message is answered with a snapshot. The driver puts
  messages on the router's input and takes whatever reached the outbox's `external` port, which has
  no pipe.
- **A crash loses the batch.** The hook drops whatever the failed actor sent in that activation,
  and the mesh drops its inputs as usual. Messages that arrived in the same batch as the bad one
  are gone, as in an actor framework that discards the mailbox on restart. State the actor
  changed earlier in that batch stays until the restart. Transient failures could be retried in
  place with `component.WithRetry` instead.
- **Restart is a message, so it is asynchronous.** Between the crash and the `restart` (four
  cycles here) the crashed actor keeps handling messages: bob answers the 500 withdrawal in
  cycle 4. Anything he took in during that window would be wiped by the reset. Actor frameworks
  suspend a failed actor until the supervisor decides; here only cycle timing keeps `t1`'s
  deposit safe.
- **Only the accounts are supervised.** The teller and the supervisor have no failure hook, so
  under `IgnoreAll` their failures would go unnoticed. A message to an unknown address goes to
  the outbox as `undeliverable`.

## Run

```
go run .
go test .
```
