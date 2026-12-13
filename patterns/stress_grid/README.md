# Stress Grid

Not a lesson about a domain: this example is here for the numbers. It builds a huge mesh of tiny
identical components and measures where F-Mesh stops scaling.

The mesh is an `N×N` grid of cells on a torus (the edges wrap around, so every cell is the same).
Each cell is piped to its four neighbours. Each activation does trivial math, so the mesh, not
the cell, dominates the cost: it averages its own value with the values its neighbours sent and
sends the result to all four. After `-cycles` activations a cell stops sending and the mesh
settles on its own, so runs at different sizes do the same work per cell.

The grid starts with one hot cell (value `N*N`) in a cold grid. The averaging gives the cell and
its four neighbours a weight of 1/5 each, so the total never changes and every value drifts to
the mean, 1. The last line of the report shows how far it got.

## How it works

- **cell `cX_Y`**: inputs `seed`, `n`, `s`, `e`, `w`; outputs `n`, `s`, `e`, `w`. What a cell
  sends on `n` arrives on its northern neighbour's `s`, and so on. State: `v` (the value) and
  `activations`.
- **cycle 1**: every cell gets its seed and sends it on. **Cycles 2..`cycles`**: every cell
  averages. **One more idle cycle** ends the run naturally.
- The cycle limit is raised to fit, the time limit is lifted, and the cycle history keeps only the
  last 2 cycles, so memory measures the mesh, not the history.
- An `AfterCycle` hook counts activations and samples `HeapInuse` (that sampling stops the world
  once per cycle; it is part of the measured time).

## Knobs

| Flag | Default | |
|---|---|---|
| `-n` | 30 | grid side; the mesh has `n*n` components and `4*n*n` pipes |
| `-cycles` | 50 | activations per cell |
| `-unlimited` | off | one goroutine per activation (`WithUnlimitedConcurrency`) instead of the default `GOMAXPROCS` worker pool |

## Results

A cloud VM with 4 vCPUs (Intel Xeon) and 15 GB RAM, Go 1.27, fmesh `main` after the structure
guardrails (unreleased, will be v1.19).

| Grid | Components | Pipes | Cycles | Total | Per cycle | Activations/s | Peak heap |
|---|---|---|---|---|---|---|---|
| 10×10, pool | 100 | 400 | 51 | 11 ms | 211 µs | 465 k | 3.6 MiB |
| 10×10, unlimited | 100 | 400 | 51 | 15 ms | 290 µs | 338 k | 4.0 MiB |
| 100×100, pool | 10 000 | 40 000 | 51 | 0.95 s | 18.7 ms | 525 k | 109 MiB |
| 100×100, unlimited | 10 000 | 40 000 | 51 | 1.17 s | 22.9 ms | 428 k | 116 MiB |
| 1000×1000, pool, `-cycles 10` | 1 000 000 | 4 000 000 | 11 | 44.6 s | 4.06 s | 224 k | 9.07 GiB |

What they say:

- Up to 10 000 components the cost per activation is flat: about 2 µs, half a million
  activations a second. The worker pool beats one goroutine per activation at both sizes where both were measured.
- **1000×1000 is where it bends.** It fits, but needs about 9 GB of heap, roughly 9 KB per cell
  with four ports each way, and building the mesh takes about 14 s of the 58 s wall time.
  Throughput halves, mostly from memory traffic and GC. At `-cycles 50` it would take about four
  minutes; 10 cycles was enough to see the trend. A bigger grid does not fit in 15 GB.

## Run

```bash
go run . -n 100 -cycles 50
go run . -n 100 -cycles 50 -unlimited

# Benchmark sizes and concurrency modes; compare two builds with benchstat
go test -run '^$' -bench . -benchmem -count 6 . | tee old.txt
# ...change something...
go test -run '^$' -bench . -benchmem -count 6 . | tee new.txt
benchstat old.txt new.txt

# The graph is written for a 3×3 grid whatever -n says
FMESH_GRAPH=1 go run .
```

The benchmark times `run`, so it includes the per-cycle heap sampling and the GC before the
run, the same as the table above.

`main_test.go` checks a 6×6 grid converges to the mean in the expected number of cycles and
activations, and that the total is kept with both concurrency modes.
