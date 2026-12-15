package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-examples/internal"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

const (
	componentFetch = "fetch"
	portName       = "name"
	portBody       = "body"
	maxAttempts    = 5
	flakyFailures  = 2 // the fetcher fails this many times before it succeeds
)

var (
	errTemporary = errors.New("service temporarily unavailable")
	errNotFound  = errors.New("not found")
)

func main() {
	fmt.Println("=== Retry Demo ===")
	fmt.Println("A flaky fetcher fails twice with a temporary error, then succeeds.")
	fmt.Println("A permanent error (not found) is not retried.")
	fmt.Println()

	svc := &flakyService{}
	fm, err := getMesh(svc)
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

	for _, name := range []string{"report.csv", "missing.csv"} {
		body, attempts, err := fetch(fm, svc, name)
		if err != nil {
			fmt.Printf("%s: failed after %d attempt(s): %v\n", name, attempts, err)
			continue
		}
		fmt.Printf("%s: got %q after %d attempt(s)\n", name, body, attempts)
	}
}

// flakyService stands for the remote side. It counts the calls it gets, so the
// count lives outside the mesh: WithRetry sets the component's State back
// before each new attempt, so a counter kept there would never pass 1.
type flakyService struct {
	calls int
}

// get fails with errTemporary for the first flakyFailures calls, then returns the contents
func (s *flakyService) get(name string) (string, error) {
	s.calls++
	fmt.Printf("  attempt %d: fetching %s\n", s.calls, name)

	if name == "missing.csv" {
		return "", fmt.Errorf("%s: %w", name, errNotFound)
	}
	if s.calls <= flakyFailures {
		return "", fmt.Errorf("%s: %w", name, errTemporary)
	}
	return "contents of " + name, nil
}

// fetch runs the mesh once for one file name and reports how many attempts the activation took
func fetch(fm *fmesh.FMesh, svc *flakyService, name string) (string, int, error) {
	svc.calls = 0
	fetcher := fm.ComponentByName(componentFetch)
	if err := fetcher.InputByName(portName).PutSignals(signal.New(name)); err != nil {
		return "", 0, fmt.Errorf("put name: %w", err)
	}

	if _, err := fm.Run(context.Background()); err != nil {
		return "", svc.calls, err
	}
	return fetcher.OutputByName(portBody).Signals().FirstPayloadOrDefault(""), svc.calls, nil
}

func getMesh(svc *flakyService) (*fmesh.FMesh, error) {
	fetcher, err := component.New(componentFetch,
		component.WithDescription("Fetches a file from a flaky service"),
		component.WithInputs(portName),
		component.WithOutputs(portBody),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			body, err := svc.get(this.InputByName(portName).Signals().FirstPayloadOrDefault(""))
			if err != nil {
				return err
			}
			return this.OutputByName(portBody).PutSignals(signal.New(body))
		}),
		// WithRetry caps the attempts; WithRetryIf picks which errors are worth another one
		component.WithRetry(maxAttempts),
		component.WithRetryIf(func(ctx context.Context, attempt int, err error) bool {
			if !errors.Is(err, errTemporary) {
				return false // a permanent error will not go away by trying again
			}
			// Back off a little longer after each failure, but never past a canceled run
			select {
			case <-time.After(time.Duration(attempt) * 20 * time.Millisecond):
				return true
			case <-ctx.Done():
				return false
			}
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("fetch component: %w", err)
	}

	fm, err := fmesh.New("retry",
		fmesh.WithErrorHandlingStrategy(fmesh.StopOnFirstErrorOrPanic),
	)
	if err != nil {
		return nil, fmt.Errorf("new mesh: %w", err)
	}
	if err := fm.AddComponents(fetcher); err != nil {
		return nil, fmt.Errorf("add components: %w", err)
	}

	return fm, nil
}
