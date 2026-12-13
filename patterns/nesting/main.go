package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-examples/internal"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/port"
	"github.com/hovsep/fmesh/signal"
)

type factorizedNumber struct {
	Num     int
	Factors []any
}

func main() {
	outerMesh, err := getMesh()
	if err != nil {
		fmt.Println("Failed to build mesh:", err)
		os.Exit(1)
	}

	handled, err := internal.HandleGraphFlag(outerMesh)
	if err != nil {
		fmt.Println("Failed to generate graph:", err)
		os.Exit(1)
	}
	if handled {
		return
	}

	if err := outerMesh.Components().ByName("starter").InputByName("in").PutSignals(signal.New(315)); err != nil {
		fmt.Println("Failed to put the input number:", err)
		os.Exit(1)
	}

	if _, err := outerMesh.Run(context.Background()); err != nil {
		fmt.Println("outer mesh failed with error:", err)
		os.Exit(1)
	}

	for sig := range outerMesh.Components().ByName("factorizer").OutputByName("out").Signals().All() {
		result, err := sig.As[factorizedNumber]()
		if err != nil {
			fmt.Println("unexpected result:", err)
			os.Exit(1)
		}
		fmt.Printf("Factors of number %d : %v \n", result.Num, result.Factors)
	}
}

func getMesh() (*fmesh.FMesh, error) {
	starter, err := component.New("starter",
		component.WithDescription("This component just holds numbers we want to factorize"),
		component.WithInputs("in"),
		component.WithOutputs("out"),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) error {
			return port.ForwardSignals(ctx, this.InputByName("in"), this.OutputByName("out"))
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("starter: %w", err)
	}

	filter, err := component.New("filter",
		component.WithDescription("In this component we can do some optional filtering"),
		component.WithInputs("in"),
		component.WithOutputs("out", "log"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			// Below 2 there is nothing to factorize, and the inner mesh's d2 stage
			// would loop forever on 0
			isValid := func(num int) bool { return num > 1 && num < 1000 }
			for sig := range this.InputByName("in").Signals().All() {
				num, err := sig.As[int]()
				if err != nil {
					return err
				}
				target := this.OutputByName("log")
				if isValid(num) {
					target = this.OutputByName("out")
				}
				if err := target.PutSignals(sig); err != nil {
					return err
				}
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("filter: %w", err)
	}

	logger, err := component.New("logger",
		component.WithDescription("Simple logger"),
		component.WithInputs("in"),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) error {
			for sig := range this.InputByName("in").Signals().All() {
				this.Logger().InfoContext(ctx, "filtered out", "number", sig.Payload())
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("logger: %w", err)
	}

	factorizer, err := component.New("factorizer",
		component.WithDescription("Prime factorization implemented as separate f-mesh"),
		component.WithInputs("in"),
		component.WithOutputs("out"),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) error {
			factorization, err := getPrimeFactorizationMesh()
			if err != nil {
				return fmt.Errorf("build sub-mesh: %w", err)
			}

			for sig := range this.InputByName("in").Signals().All() {
				if err := factorization.Components().ByName("starter").InputByName("in").PutSignals(sig); err != nil {
					return err
				}
				_, err := factorization.Run(ctx)
				if err != nil {
					return fmt.Errorf("inner mesh failed: %w", err)
				}
				factors := slices.Collect(factorization.Components().ByName("results").OutputByName("factors").Signals().Payloads())
				number, err := sig.As[int]()
				if err != nil {
					return err
				}
				err = this.OutputByName("out").PutSignals(signal.New(factorizedNumber{
					Num:     number,
					Factors: factors,
				}))
				if err != nil {
					return err
				}
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("factorizer: %w", err)
	}

	if err := starter.OutputByName("out").PipeTo(filter.InputByName("in")); err != nil {
		return nil, fmt.Errorf("pipe starter→filter: %w", err)
	}
	if err := filter.OutputByName("log").PipeTo(logger.InputByName("in")); err != nil {
		return nil, fmt.Errorf("pipe filter→logger: %w", err)
	}
	if err := filter.OutputByName("out").PipeTo(factorizer.InputByName("in")); err != nil {
		return nil, fmt.Errorf("pipe filter→factorizer: %w", err)
	}

	outerMesh, err := fmesh.New("outer",
		fmesh.WithErrorHandlingStrategy(fmesh.StopOnFirstErrorOrPanic),
		fmesh.WithLogger(slog.New(slog.NewTextHandler(os.Stdout, nil))),
	)
	if err != nil {
		return nil, fmt.Errorf("new outer mesh: %w", err)
	}
	if err := outerMesh.AddComponents(starter, filter, logger, factorizer); err != nil {
		return nil, fmt.Errorf("add components: %w", err)
	}

	return outerMesh, nil
}

func getPrimeFactorizationMesh() (*fmesh.FMesh, error) {
	starter, err := component.New("starter",
		component.WithDescription("Load the number to be factorized"),
		component.WithInputs("in"),
		component.WithOutputs("out"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			return this.OutputByName("out").PutSignals(this.InputByName("in").Signals().First())
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("starter: %w", err)
	}

	d2, err := component.New("d2",
		component.WithDescription("Divide by smallest prime (2) to handle even factors"),
		component.WithInputs("in"),
		component.WithOutputs("out", "factor"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			number, err := this.InputByName("in").Signals().FirstAs[int]()
			if err != nil {
				return err
			}
			for number%2 == 0 {
				if err := this.OutputByName("factor").PutSignals(signal.New(2)); err != nil {
					return err
				}
				number /= 2
			}
			return this.OutputByName("out").PutSignals(signal.New(number))
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("d2: %w", err)
	}

	dodd, err := component.New("dodd",
		component.WithDescription("Divide by odd primes starting from 3"),
		component.WithInputs("in"),
		component.WithOutputs("out", "factor"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			number, err := this.InputByName("in").Signals().FirstAs[int]()
			if err != nil {
				return err
			}
			divisor := 3
			for number > 1 && divisor*divisor <= number {
				for number%divisor == 0 {
					if err := this.OutputByName("factor").PutSignals(signal.New(divisor)); err != nil {
						return err
					}
					number /= divisor
				}
				divisor += 2
			}
			return this.OutputByName("out").PutSignals(signal.New(number))
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("dodd: %w", err)
	}

	finalPrime, err := component.New("final_prime",
		component.WithDescription("Store the last remaining prime factor, if any"),
		component.WithInputs("in"),
		component.WithOutputs("factor"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			number, err := this.InputByName("in").Signals().FirstAs[int]()
			if err != nil {
				return err
			}
			if number > 1 {
				return this.OutputByName("factor").PutSignals(signal.New(number))
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("finalPrime: %w", err)
	}

	results, err := component.New("results",
		component.WithDescription("factors holder"),
		component.WithInputs("factor"),
		component.WithOutputs("factors"),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) error {
			return port.ForwardSignals(ctx, this.InputByName("factor"), this.OutputByName("factors"))
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("results: %w", err)
	}

	if err := starter.OutputByName("out").PipeTo(d2.InputByName("in")); err != nil {
		return nil, fmt.Errorf("pipe starter→d2: %w", err)
	}
	if err := d2.OutputByName("out").PipeTo(dodd.InputByName("in")); err != nil {
		return nil, fmt.Errorf("pipe d2→dodd: %w", err)
	}
	if err := dodd.OutputByName("out").PipeTo(finalPrime.InputByName("in")); err != nil {
		return nil, fmt.Errorf("pipe dodd→finalPrime: %w", err)
	}
	if err := d2.OutputByName("factor").PipeTo(results.InputByName("factor")); err != nil {
		return nil, fmt.Errorf("pipe d2→results: %w", err)
	}
	if err := dodd.OutputByName("factor").PipeTo(results.InputByName("factor")); err != nil {
		return nil, fmt.Errorf("pipe dodd→results: %w", err)
	}
	if err := finalPrime.OutputByName("factor").PipeTo(results.InputByName("factor")); err != nil {
		return nil, fmt.Errorf("pipe finalPrime→results: %w", err)
	}

	algoMesh, err := fmesh.New("prime factors algo",
		fmesh.WithDescription("Pass single signal to starter"),
		fmesh.WithErrorHandlingStrategy(fmesh.StopOnFirstErrorOrPanic),
	)
	if err != nil {
		return nil, fmt.Errorf("new algo mesh: %w", err)
	}
	if err := algoMesh.AddComponents(starter, d2, dodd, finalPrime, results); err != nil {
		return nil, fmt.Errorf("add algo components: %w", err)
	}

	return algoMesh, nil
}
