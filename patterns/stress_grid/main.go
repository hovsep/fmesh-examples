package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-examples/internal"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

const (
	portSeed = "seed"
	stateV   = "v"
	stateN   = "activations"
)

// Each cell talks to its four neighbours on a torus: what a cell sends on its
// "n" output arrives on the northern neighbour's "s" input, and so on.
var directions = [4]struct{ out, in string }{
	{"n", "s"}, {"s", "n"}, {"e", "w"}, {"w", "e"},
}

func main() {
	n := flag.Int("n", 30, "grid side: the mesh has n*n cells")
	rounds := flag.Int("cycles", 50, "activations per cell; the run takes this many cycles plus one idle cycle")
	unlimited := flag.Bool("unlimited", false, "one goroutine per activation (WithUnlimitedConcurrency) instead of the GOMAXPROCS worker pool")
	flag.Parse()

	if os.Getenv("FMESH_GRAPH") == "1" {
		*n = 3 // a graph of a big grid is unreadable
	}

	fm, err := newGrid(*n, *rounds, *unlimited)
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

	r, err := run(fm, *n)
	if err != nil {
		fmt.Println("Run failed:", err)
		os.Exit(1)
	}
	r.print(os.Stdout)
}

// newGrid builds an n×n torus of identical cells. A cell keeps a value. Each
// activation averages it with the values its neighbours sent and sends the
// result to all four of them; after rounds activations it stops sending, so
// the mesh settles on its own.
func newGrid(n, rounds int, unlimited bool) (*fmesh.FMesh, error) {
	if n < 1 || rounds < 1 {
		return nil, errors.New("n and cycles must be at least 1")
	}
	opts := []fmesh.Option{
		fmesh.WithDescription(fmt.Sprintf("%d×%d torus of averaging cells", n, n)),
		fmesh.WithCyclesLimit(rounds + 2),
		fmesh.WithUnlimitedTime(),
		// Keep only the last cycles, so memory measures the mesh, not the history.
		fmesh.WithCyclesHistoryLimit(2),
	}
	if unlimited {
		opts = append(opts, fmesh.WithUnlimitedConcurrency())
	}
	fm, err := fmesh.New("stress grid", opts...)
	if err != nil {
		return nil, err
	}

	cells := make([]*component.Component, 0, n*n)
	for y := range n {
		for x := range n {
			c, err := newCell(cellName(x, y), rounds)
			if err != nil {
				return nil, err
			}
			cells = append(cells, c)
		}
	}
	at := func(x, y int) *component.Component { return cells[((y+n)%n)*n+(x+n)%n] }
	for y := range n {
		for x := range n {
			c := at(x, y)
			neighbours := [4]*component.Component{at(x, y-1), at(x, y+1), at(x+1, y), at(x-1, y)}
			for i, d := range directions {
				if err := c.OutputByName(d.out).PipeTo(neighbours[i].InputByName(d.in)); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := fm.AddComponents(cells...); err != nil {
		return nil, err
	}
	return fm, nil
}

func cellName(x, y int) string { return fmt.Sprintf("c%d_%d", x, y) }

func newCell(name string, rounds int) (*component.Component, error) {
	return component.New(name,
		component.WithInputs(portSeed, "n", "s", "e", "w"),
		component.WithOutputs("n", "s", "e", "w"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			sum, count := 0.0, 0
			for p := range this.Inputs().All() {
				for sig := range p.Signals().All() {
					v, err := sig.As[float64]()
					if err != nil {
						return err
					}
					sum += v
					count++
				}
			}
			state := this.State()
			if this.InputByName(portSeed).HasSignals() {
				state.Set(stateV, sum/float64(count))
			} else {
				// Weight 1/5 each for the cell and its four neighbours: the grid's
				// total stays the same, and every value drifts to the mean.
				v, err := state.GetTyped[float64](stateV)
				if err != nil {
					return err
				}
				state.Set(stateV, (v+sum)/float64(count+1))
			}
			done := state.UpdateAndGet(stateN, func(old any) any {
				if old == nil {
					return 1
				}
				return old.(int) + 1
			}).(int)
			if done >= rounds {
				return nil
			}
			v := signal.New(state.Get(stateV))
			for _, d := range directions {
				if err := this.OutputByName(d.out).PutSignals(v); err != nil {
					return err
				}
			}
			return nil
		}),
	)
}

// seed puts the starting values on the cells: a single hot cell in a cold grid.
func seed(fm *fmesh.FMesh, n int) error {
	for y := range n {
		for x := range n {
			v := 0.0
			if x == 0 && y == 0 {
				v = float64(n * n) // so the mean is 1
			}
			if err := fm.ComponentByName(cellName(x, y)).InputByName(portSeed).PutSignals(signal.New(v)); err != nil {
				return err
			}
		}
	}
	return nil
}

type report struct {
	components, pipes, cycles, activations int
	elapsed                                time.Duration
	peakHeap, allocBytes, allocs           uint64
	minV, maxV                             float64
}

func run(fm *fmesh.FMesh, n int) (*report, error) {
	if err := seed(fm, n); err != nil {
		return nil, err
	}
	r := &report{components: fm.Components().Len()}
	for c := range fm.Components().All() {
		for p := range c.Outputs().All() {
			r.pipes += p.Pipes().Len()
		}
	}

	if err := fm.SetupHooks(func(h *fmesh.Hooks) {
		h.AfterCycle(func(_ context.Context, c *fmesh.CycleContext) error {
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			r.peakHeap = max(r.peakHeap, ms.HeapInuse)
			for res := range c.Cycle.ActivationResults().All() {
				if res.Activated() {
					r.activations++
				}
			}
			return nil
		})
	}); err != nil {
		return nil, err
	}

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	ri, err := fm.Run(context.Background())
	r.elapsed = time.Since(start)
	runtime.ReadMemStats(&after)
	if err != nil {
		return nil, err
	}
	r.cycles = ri.Cycles.Last().Number()
	r.allocBytes = after.TotalAlloc - before.TotalAlloc
	r.allocs = after.Mallocs - before.Mallocs

	r.minV, r.maxV = 1e300, -1e300
	for c := range fm.Components().All() {
		v, err := c.State().GetTyped[float64](stateV)
		if err != nil {
			return nil, err
		}
		r.minV, r.maxV = min(r.minV, v), max(r.maxV, v)
	}
	return r, nil
}

func (r *report) print(w *os.File) {
	perCycle := r.elapsed / time.Duration(max(r.cycles, 1))
	_, _ = fmt.Fprintf(w, `components   %d
pipes        %d
cycles       %d
activations  %d
total time   %v
per cycle    %v
act/s        %.0f
peak heap    %.1f MiB
allocated    %.1f MiB in %d allocations
cell values  %.4f .. %.4f (mean 1)
`, r.components, r.pipes, r.cycles, r.activations, r.elapsed.Round(time.Millisecond), perCycle.Round(time.Microsecond),
		float64(r.activations)/r.elapsed.Seconds(), float64(r.peakHeap)/(1<<20), float64(r.allocBytes)/(1<<20), r.allocs, r.minV, r.maxV)
}
