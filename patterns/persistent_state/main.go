package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-examples/internal"
	files "github.com/hovsep/fmesh-hub/plugins/statestore-files"
	"github.com/hovsep/fmesh/component"
)

const (
	componentCounter = "counter"
	portVisitor      = "visitor"
	keyTotal         = "total"
)

var errEmptyName = errors.New("empty visitor name")

func main() {
	dir := flag.String("state", "state", "directory the counter's State is kept in")
	flag.Parse()

	fmt.Println("=== Persistent State Demo ===")
	fmt.Println("A visit counter whose State is kept in files: run it again and the counts go on.")
	fmt.Println()

	fm, err := getMesh(*dir)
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

	visitors := flag.Args()
	if len(visitors) == 0 {
		visitors = []string{"alice", "bob", "alice"}
	}

	report, err := visit(fm, visitors)
	if err != nil {
		fmt.Println("Run failed:", err)
		os.Exit(1)
	}
	fmt.Print(report)
	fmt.Printf("\nState is in %s/. Run again to keep counting, delete the directory to start over.\n", *dir)
}

// visit runs the mesh once for a batch of visitors and reports the counts
// kept so far, including those of earlier runs
func visit(fm *fmesh.FMesh, visitors []string) (string, error) {
	counter := fm.ComponentByName(componentCounter)
	payloads := make([]any, 0, len(visitors))
	for _, v := range visitors {
		payloads = append(payloads, v)
	}
	if err := counter.InputByName(portVisitor).PutPayloads(payloads...); err != nil {
		return "", fmt.Errorf("put visitors: %w", err)
	}
	if _, err := fm.Run(context.Background()); err != nil {
		return "", err
	}

	names := make([]string, 0)
	for key := range counter.State().All() {
		if key != keyTotal {
			names = append(names, key)
		}
	}
	sort.Strings(names)

	var b strings.Builder
	for _, name := range names {
		n, err := counter.State().GetTyped[int](name)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "  %-8s %d visit(s)\n", name, n)
	}
	total, err := counter.State().GetTyped[int](keyTotal)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "  %-8s %d\n", keyTotal, total)
	return b.String(), nil
}

func getMesh(dir string) (*fmesh.FMesh, error) {
	counter, err := component.New(componentCounter,
		component.WithDescription("Counts visits per visitor, kept in files"),
		component.WithInputs(portVisitor),
		component.WithInitialState(func(s component.State) { s.Set(keyTotal, 0) }),
		// The plugin loads State from dir before the first activation and
		// writes the changed keys back after each activation that succeeds;
		// a failed activation rolls State back to the last commit
		files.WithStore(dir),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			for sig := range this.InputByName(portVisitor).Signals().All() {
				name, err := sig.As[string]()
				if err != nil {
					return err
				}
				if name == "" {
					return errEmptyName // nothing of this batch is kept
				}
				this.State().Upsert(name, func(old any) any {
					if old == nil {
						return 1
					}
					return old.(int) + 1
				})
				this.State().Upsert(keyTotal, func(old any) any { return old.(int) + 1 })
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("counter component: %w", err)
	}

	fm, err := fmesh.New("visits",
		fmesh.WithErrorHandlingStrategy(fmesh.StopOnFirstErrorOrPanic),
	)
	if err != nil {
		return nil, fmt.Errorf("new mesh: %w", err)
	}
	if err := fm.AddComponents(counter); err != nil {
		return nil, fmt.Errorf("add components: %w", err)
	}
	return fm, nil
}
