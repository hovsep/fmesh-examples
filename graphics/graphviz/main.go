package main

import (
	"context"
	"fmt"
	"os"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-examples/internal"
	"github.com/hovsep/fmesh-hub/export/dot"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/port"
	"github.com/hovsep/fmesh/signal"
)

func main() {
	fmt.Println("=== Car Drivetrain Simulation with DOT Graph Export ===")
	fmt.Println("Architecture: Engine -> Clutch -> Gearbox -> Wheels")
	fmt.Println("Each activation cycle, signals flow through the chain, and every activated component is highlighted in the DOT output.")

	// The exporter is a plain value: it only reads the mesh, so nothing is
	// attached to it. One exporter serves the structure and every cycle.
	graphviz := dot.New()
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

	fmt.Println("Starting engine...")
	if err := fm.ComponentByName("engine").InputByName("start").PutSignals(signal.New("launch")); err != nil {
		fmt.Println("Failed to start the engine:", err)
		os.Exit(1)
	}

	runtimeInfo, err := fm.Run(context.Background())
	if err != nil {
		fmt.Println("Pipeline finished with error:", err)
		os.Exit(1)
	}
	fmt.Printf("Simulation completed — %d activation cycle(s) executed\n", runtimeInfo.Cycles.Len())

	fmt.Println("The mesh successfully finished, so we can try to export it as DOT graph")
	fmt.Println("learn more about DOT at https://graphviz.org/")

	staticGraphBytes, err := graphviz.Export(fm)
	if err != nil {
		fmt.Println("can not export static graph:", err)
		os.Exit(1)
	}

	fmt.Println("The mesh static (without activation cycles info) DOT graph:")
	fmt.Println(string(staticGraphBytes))

	if err := writeGraphToFile(staticGraphBytes, "static_graph.dot"); err != nil {
		fmt.Println("failed to write static graph:", err)
		os.Exit(1)
	}

	fmt.Println("Also you can create a graph representation of each activation cycle ! (activated components will be highlighted with different color)")
	// RuntimeInfo.Cycles holds the cycles of the run (the last 1000 by default).
	for c := range runtimeInfo.Cycles.All() {
		cycleGraph, err := graphviz.ExportCycle(fm, c)
		if err != nil {
			fmt.Println("can not export cycle graph:", err)
			os.Exit(1)
		}
		fmt.Printf("Cycle #%d graph:\n", c.Number())
		fmt.Println(string(cycleGraph))
		// Zero-padded, so the frames sort in cycle order when globbed into a GIF
		if err := writeGraphToFile(cycleGraph, fmt.Sprintf("cycle-%03d.dot", c.Number())); err != nil {
			fmt.Println("failed to write cycle graph:", err)
		}
	}

	fmt.Println("You can inspect the graphs using online editors like https://edotor.net")
	fmt.Println("All generated graphs are also written as local files")
	fmt.Println("Want to convert all .dot files to images? Run the following command:")
	bashCmd := `for f in *.dot; do dot -Tpng "$f" -o "${f%.dot}.png"; done`
	fmt.Println(bashCmd)
	fmt.Println("Then stitch the cycle frames into an animated GIF (needs ImageMagick):")
	fmt.Println("magick -delay 100 -loop 0 cycle-*.png mesh.gif")
	fmt.Println("=== DOT Export Complete ===")
}

func getMesh() (*fmesh.FMesh, error) {
	engine, err := component.New("engine",
		component.WithDescription("Sends out rotation signal once started"),
		component.WithInputs("start"),
		component.WithOutputs("rotation"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			revolution := signal.New(10).WithMeta("direction", "clockwise")
			return this.OutputByName("rotation").PutSignals(revolution)
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("engine component: %w", err)
	}

	clutch, err := component.New("clutch",
		component.WithDescription("Simple clutch"),
		component.WithInputs("rotation"),
		component.WithOutputs("rotation"),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) error {
			return port.ForwardSignals(ctx, this.InputByName("rotation"), this.OutputByName("rotation"))
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("clutch component: %w", err)
	}

	gearbox, err := component.New("gearbox",
		component.WithDescription("⚙️"),
		component.WithInputs("rotation"),
		component.WithOutputs("rotation"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			for s := range this.InputByName("rotation").Signals().All() {
				rotationAfter := s.MapPayload(func(payload any) any {
					return payload.(int) / 2
				})
				if err := this.OutputByName("rotation").PutSignals(rotationAfter); err != nil {
					return err
				}
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("gearbox component: %w", err)
	}

	wheels, err := component.New("wheels",
		component.WithDescription("🚗"),
		component.WithInputs("rotation"),
		component.WithOutputs("rotation"),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) error {
			return port.ForwardSignals(ctx, this.InputByName("rotation"), this.OutputByName("rotation"))
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("wheels component: %w", err)
	}

	if err := engine.OutputByName("rotation").PipeTo(clutch.InputByName("rotation")); err != nil {
		return nil, fmt.Errorf("pipe engine→clutch: %w", err)
	}
	if err := clutch.OutputByName("rotation").PipeTo(gearbox.InputByName("rotation")); err != nil {
		return nil, fmt.Errorf("pipe clutch→gearbox: %w", err)
	}
	if err := gearbox.OutputByName("rotation").PipeTo(wheels.InputByName("rotation")); err != nil {
		return nil, fmt.Errorf("pipe gearbox→wheels: %w", err)
	}

	fm, err := fmesh.New("graph",
		fmesh.WithDescription("Simple car mechanics simulation"),
		fmesh.WithErrorHandlingStrategy(fmesh.StopOnFirstErrorOrPanic),
	)
	if err != nil {
		return nil, fmt.Errorf("new mesh: %w", err)
	}
	if err := fm.AddComponents(engine, clutch, gearbox, wheels); err != nil {
		return nil, fmt.Errorf("add components: %w", err)
	}

	return fm, nil
}

func writeGraphToFile(data []byte, fileName string) error {
	if len(data) == 0 {
		return fmt.Errorf("no data to write")
	}

	root, err := os.OpenRoot(".")
	if err != nil {
		return fmt.Errorf("open root: %w", err)
	}
	defer root.Close()

	file, err := root.Create(fileName)
	if err != nil {
		return fmt.Errorf("create file: %w", err)
	}
	defer file.Close()

	n, err := file.Write(data)
	if err != nil {
		return fmt.Errorf("write file: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("written 0 bytes")
	}
	return nil
}
