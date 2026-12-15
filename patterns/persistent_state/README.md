# Persistent State

This example teaches how to keep a component's `State` across processes: the hub's [`statestore`](https://github.com/hovsep/fmesh-hub/tree/main/plugins/statestore) plugin syncs `State` with a store, and [`statestore-files`](https://github.com/hovsep/fmesh-hub/tree/main/plugins/statestore-files) is a store that keeps it in files. The activation function only uses `State` as usual; the plugin loads and saves it.

The scenario is a visit counter. Each run counts the visitors given on the command line, per name and in total. Run it again and the counts go on from where the last run left them, because the counter's `State` lives in `state/`.

## How it works

- **`counter`** — input `visitor`. For each name it bumps a per-name key and the `total` key with `State().Upsert`. `component.WithInitialState` sets `total` to 0 for a fresh store; a stored value wins over it.
- **`files.WithStore(dir)`** — a component option (`statestore.WithStore(files.New(dir))`). Before the first activation it loads the component's `State` from `dir`; after each activation that succeeds it writes the changed keys back, one JSON file per mesh and component (`visits%2Fcounter.json`). Values are Gob-encoded by default, so an `int` comes back as an `int` and `State().GetTyped[int]` reads it.
- **Rollback** — an empty name makes the activation fail with `errEmptyName`. The plugin then sets `State` back to the last committed values, so no name of that batch is counted, and with `StopOnFirstErrorOrPanic` the error is what `fm.Run` returns.
- **`visit`** puts the names on `visitor`, runs the mesh once and reads the counts from `State`.

`main_test.go` builds a second mesh on the same directory, as the next process would, and checks the counts go on, and checks that a failed batch is not kept.

![Mesh graph](./visits-graph.svg)

## Run

```bash
go run .              # counts alice, bob, alice
go run . bob carol    # counts go on from the last run
go run . -state /tmp/visits alice

rm -rf state          # start over

# Write the graph files (visits-graph.dot / .svg) instead of running
FMESH_GRAPH=1 go run .
```
