# Sensor Feed

This example teaches how to feed a mesh while it runs: the hub's [`feed`](https://github.com/hovsep/fmesh-hub/tree/main/plugins/feed) plugin takes messages from a Go channel and puts their signals on input ports between cycles. `fm.Run` is called once; the readings arrive during that run. Compare [Async Input](../async_input), which calls `Run` again for every input instead.

The scenario is a room temperature monitor. A goroutine plays the sensors and sends one `room=degrees` line every 20 ms. The mesh parses each line, keeps per-room stats and prints an alert above 30 degrees. When the sensors are done they send a stop message, the mesh finishes what it has and stops, and `main` prints the stats.

## How it works

- **`feed.WithChannel(ch, feed.WithBatch(0), feed.WithReadTimeout(5*time.Millisecond))`** — a mesh option. Before each cycle the plugin takes every message waiting on `ch` (batch `0`), waiting up to 5 ms when the channel is empty. A message is built with `feed.PutPayloads(component, port, payloads...)`.
- **`keepalive`** — inputs `in`, `stop`; output `out`, piped back to its own `in` and seeded with one signal. A mesh stops as soon as no component activates, and it never waits for the channel, so without this loop it would stop before the first reading. While nothing is on `stop` it puts the loop signal back; once the sensors send `feed.PutPayloads("keepalive", "stop", true)` it puts nothing, and the mesh stops naturally after the last reading is processed.
- **`parse`** — input `raw`, output `reading`. Splits each `room=degrees` line into a `reading` struct and skips lines that do not parse (`kitchen=bad`).
- **`monitor`** — input `reading`. Keeps a `stats` value (count, sum, max) per room in its `State`, read with `State().GetTyped[stats]`, and prints an alert for readings above 30.
- The mesh uses `fmesh.WithUnlimitedCycles()`, since the keepalive loop runs a cycle every few milliseconds, and a 10 s `WithTimeLimit` as a safety net.

`main_test.go` sends readings with no delay and checks the per-room report, and checks that a lone stop message ends the run.

![Mesh graph](./sensor%20feed-graph.svg)

## Run

```bash
go run .

# Write the graph files (sensor feed-graph.dot / .svg) instead of running
FMESH_GRAPH=1 go run .
```
