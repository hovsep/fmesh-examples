<div align="center">
  <h1>F-Mesh Examples</h1>
  <p>Real-world examples of Flow-Based Programming with F-Mesh</p>

[![CI](https://github.com/hovsep/fmesh-examples/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/hovsep/fmesh-examples/actions/workflows/ci.yml)
[![F-Mesh](https://img.shields.io/github/v/release/hovsep/fmesh?label=F-Mesh)](https://github.com/hovsep/fmesh/releases/latest)
[![Go Version](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go)](https://go.dev/)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)

[![GitHub stars](https://img.shields.io/github/stars/hovsep/fmesh-examples?style=social)](https://github.com/hovsep/fmesh-examples/stargazers)
[![GitHub issues](https://img.shields.io/github/issues/hovsep/fmesh-examples)](https://github.com/hovsep/fmesh-examples/issues)
[![GitHub last commit](https://img.shields.io/github/last-commit/hovsep/fmesh-examples)](https://github.com/hovsep/fmesh-examples/commits/main)
[![GitHub contributors](https://img.shields.io/github/contributors/hovsep/fmesh-examples)](https://github.com/hovsep/fmesh-examples/graphs/contributors)

</div>

---

## About

This repository contains practical examples demonstrating [F-Mesh](https://github.com/hovsep/fmesh) - a Flow-Based Programming framework for Go. Each example shows how to model real-world systems as computational graphs with interconnected components.

**What is F-Mesh?**

F-Mesh is an FBP-inspired framework that lets you express your program as a mesh of components connected by pipes. Instead of writing imperative code, you describe how data flows through your system, making complex interactions more natural and maintainable. [Learn more in the wiki](https://github.com/hovsep/fmesh/wiki).

---

## Examples

Examples are grouped by what they teach, not by what they compute. Start at the top.

### `basics/` — everyday meshes

| Example | Description |
|---------|-------------|
| [String Processing](./basics/string_processing) | Two components and one pipe: the smallest useful mesh |
| [Filter](./basics/filter) | Routing signals to different outputs by metadata |
| [Pipeline](./basics/pipeline) | A multi-stage chain that reads stdin and files |

### `patterns/` — how a mesh is wired and driven

| Example | Description |
|---------|-------------|
| [Fibonacci](./patterns/fibonacci) | Cycles: a component's outputs piped back into its own inputs |
| [Auto-diff](./patterns/autodiff) | The mesh is the computation graph: a neural network learns XOR with values flowing forward and gradients flowing back through reverse pipes |
| [Nesting](./patterns/nesting) | Composition: a component whose activation runs a whole inner mesh |
| [FPGA](./patterns/fpga) | A board of generic logic cells flashed at runtime from a Verilog-like file: the same mesh becomes an adder, then a counter |
| [Hypergraph](./patterns/hypergraph) | Edges that join many nodes to many: a chemical plant where every reaction is one component with one input for all its reactants and one output for all its products, firing only when every reactant is there |
| [Load Balancer](./patterns/load_balancer) | Indexed ports and component state: round-robin across N workers |
| [Persistent State](./patterns/persistent_state) | State that outlives the process: the hub `statestore` plugin keeps a visit counter in files, so each run goes on from the last |
| [Tree Search](./patterns/tree_search) | A generated tree, one component per node: a search goes down as a wave, one level per cycle, and the answers merge on the way back up |
| [Async Input](./patterns/async_input) | Driving a mesh from outside: signals injected on a ticker, results drained into a channel |
| [Sensor Feed](./patterns/sensor_feed) | Feeding a running mesh: the hub `feed` plugin delivers sensor readings from a channel between cycles, one `Run` for the whole stream |
| [Retry](./patterns/retry) | Retrying a failing activation: temporary errors get another attempt with backoff, permanent ones do not |
| [State Machine](./patterns/state_machine) | An FSM out of nothing but fmesh: states are components, transitions are pipes, the current state is a mesh metadata entry — the mesh graph is the state diagram |
| [Actor Model](./patterns/actor_model) | Actors out of plain components: mailboxes, a router, ask/reply, `become` and a supervisor that restarts a crashed account; state changes only in response to messages |
| [Unix Pipes](./patterns/unix_pipes) | A shell job as a mesh: unix commands as components, one log analysed three ways at once and joined into one report |
| [DNS](./patterns/dns) | Request/response over pipes: a recursive resolver with a TTL cache walks root, TLD and authoritative servers one hop per cycle, so a cache hit is visibly shorter than a miss |
| [Stress Grid](./patterns/stress_grid) | Not a lesson but a benchmark: an N×N torus of identical averaging cells, up to a million components, to find where F-Mesh stops scaling |
| [Rule Engine](./patterns/rule_engine) | Rules from a config file compiled into a mesh: shared conditions, all/any rules, actions, rebuilt from the file on every run |

### `simulation/` — systems evolving over time

| Example | Description |
|---------|-------------|
| [Electric Circuit](./simulation/electric_circuit) | A supply/demand feedback loop with degrading state |
| [Combustion Engine](./simulation/combustion_engine) | A four-cylinder engine you drive from the browser, part by part: 39 components from the valves to the fuse box, with the crankshaft driving the next stroke |
| [Basic CAN Bus](./simulation/can_bus/basic) | One bus fanning every frame out to all connected ECUs |
| [Advanced CAN Bus](./simulation/can_bus/advanced) | Full CAN protocol with ISO-TP, arbitration and diagnostics |
| [Elevator](./simulation/elevator) | Two elevators down to the last button, LED, door lock and brake: 119 components, played in the browser, every click a signal into the mesh |
| [Life](./simulation/life) | A step simulation of human physiology inside a habitat |
| [Restaurant](./simulation/restaurant) | One day in a restaurant, one mesh run per minute: parties arrive, wait, eat and leave; swap the host or add tables and run the day again to see what the owner's choices are worth |

These share [`simulation/sim`](./simulation/sim) — a small library for building simulations on an f-mesh (engines, simulated time, commands, scheduling, telemetry). It is a library, not an example.

### `graphics/` — pixels

| Example | Description |
|---------|-------------|
| [Graphviz](./graphics/graphviz) | Exporting mesh topology to DOT/SVG, with activated components highlighted |
| [Ray Tracer](./graphics/ray_tracer) | Wavefront 3D ray tracer: parallel tile bands and a reflection cycle |

### `web/` — meshes in the browser

| Example | Description |
|---------|-------------|
| [Validation](./web/validation) | Email address validation compiled to WebAssembly: one signal fans out to eight checks and fans in to one verdict, all in the page, served as static files |

---

## Testing

`go test ./...` runs every example's tests, including the elevator's and the engine's HTTP servers (fast: no browser, no real time). The two browser demos also have end-to-end tests in [`e2e/`](./e2e), a separate module that builds each demo, runs it on a free port and drives it in the Google Chrome installed on your machine through [playwright-go](https://github.com/playwright-community/playwright-go) (the Playwright driver is downloaded once, into your cache). They are meant to be run one suite at a time:

```bash
make e2e-elevator
make e2e-engine
E2E_HEADFUL=1 make e2e-engine   # watch the browser
```

---

## Quick Start

### Prerequisites

- Go 1.27 or later
- Git

### Running Examples

```bash
# Clone
git clone https://github.com/hovsep/fmesh-examples.git
cd fmesh-examples

# Run any example, from the repo root...
go run ./patterns/fibonacci
go run ./simulation/electric_circuit
go run ./graphics/ray_tracer

# ...or from the example's own directory
cd patterns/fibonacci && go run .

# Build all examples
make build

# Generate visualization graphs
make graph
```

---

## Project Structure

```
fmesh-examples/
├── basics/                  # everyday meshes
├── patterns/                # how a mesh is wired and driven
│   └── fibonacci/
│       ├── main.go          # example code
│       ├── *-graph.dot      # graphviz source (generated)
│       └── *-graph.svg      # visual diagram (generated)
├── simulation/              # systems evolving over time
│   ├── sim/                 # shared simulation library — not an example
│   ├── electric_circuit/
│   ├── can_bus/
│   │   ├── basic/main.go
│   │   └── advanced/
│   │       ├── main.go
│   │       └── can/         # reusable CAN components
│   └── life/
├── graphics/                # pixels
├── web/                     # meshes compiled to WebAssembly, run in the page
└── internal/                # FMESH_GRAPH helper, shared by every example
```

Each example is a standalone Go program, runnable either from the repo root (`go run ./patterns/fibonacci`) or from its own directory (`cd patterns/fibonacci && go run .`). Visualization files (`*-graph.dot` and `*-graph.svg`) are generated using `make graph`, and land in the example's own directory.

---

## Contributing

We welcome new examples from any domain: simulations, data processing, protocols, algorithms, or real-world systems.

### How to Contribute

1. **Fork** this repository

2. **Create** a new directory under the category that fits what your example teaches
   (`basics`, `patterns`, `simulation`, `graphics` or `web` — add a new category if none fit):
   ```bash
   mkdir patterns/my_example
   cd patterns/my_example
   ```

3. **Write** your example in `main.go`:
   - Follow existing patterns
   - Add comments explaining the scenario and concepts
   - Keep it focused on one concept

4. **Generate visualization** (optional):
   ```bash
   FMESH_GRAPH=1 go run .
   ```

5. **Test** your example:
   ```bash
   go run .
   go test .   # if it has tests
   ```

6. **Update README.md**:
   - Add your example to its category's table with a brief description

7. **Submit** a pull request

### Example Template

```go
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-examples/internal"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

// Description of what this example demonstrates.
// Run: go run .

func main() {
	fm, err := getMesh()
	if err != nil {
		fmt.Println("Failed to build mesh:", err)
		os.Exit(1)
	}

	handled, err := internal.HandleGraphFlag(fm)
	if err != nil {
		fmt.Println("Failed to generate graph:", err)
		os.Exit(1)
	}
	if handled {
		return
	}

	if err := fm.ComponentByName("processor").InputByName("in").PutSignals(signal.New("hello")); err != nil {
		fmt.Println("Failed to seed the mesh:", err)
		os.Exit(1)
	}

	if _, err := fm.Run(context.Background()); err != nil {
		fmt.Println("Mesh finished with error:", err)
		os.Exit(1)
	}

	result := fm.ComponentByName("processor").OutputByName("out").Signals().FirstPayloadOrNil()
	fmt.Println("Result:", result)
}

func getMesh() (*fmesh.FMesh, error) {
	processor, err := component.New("processor",
		component.WithInputs("in"),
		component.WithOutputs("out"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			input := this.InputByName("in").Signals().FirstPayloadOrDefault("")
			// Your logic here
			return this.OutputByName("out").PutSignals(signal.New(input))
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("processor component: %w", err)
	}

	fm, err := fmesh.New("example")
	if err != nil {
		return nil, fmt.Errorf("new mesh: %w", err)
	}
	if err := fm.AddComponents(processor); err != nil {
		return nil, fmt.Errorf("add components: %w", err)
	}

	// Connect components with PipeTo here

	return fm, nil
}
```

### Guidelines

- One concept per example
- Well-commented code explaining the "why"
- Real-world scenarios preferred
- Self-contained and tested

---

## Resources

- **[F-Mesh Repository](https://github.com/hovsep/fmesh)** - Main framework
- **[F-Mesh Wiki](https://github.com/hovsep/fmesh/wiki)** - Complete documentation
- **[F-Mesh Hub](https://github.com/hovsep/fmesh-hub)** - Extensions: exporters (DOT and other formats), plugins, state stores and tools
- **[Flow-Based Programming](https://jpaulm.github.io/fbp/)** - Learn about FBP (by J. Paul Morrison)

---

## License

MIT License - see [LICENSE](LICENSE) file for details.

---

<div align="center">
  <p>Built with <a href="https://github.com/hovsep/fmesh">F-Mesh</a></p>
  <p>Questions? Open an <a href="https://github.com/hovsep/fmesh-examples/issues">issue</a> or check the <a href="https://github.com/hovsep/fmesh/wiki">wiki</a></p>
</div>
