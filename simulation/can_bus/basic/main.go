package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-examples/internal"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/port"
	"github.com/hovsep/fmesh/signal"
)

const (
	portIn             = "rx"
	portOut            = "tx"
	stateNodeId        = "id"
	componentBus       = "bus"
	delayBetweenFrames = 1000 * time.Millisecond
)

type CanFrame struct {
	Id   int
	Data []byte
}

func main() {
	fm, err := getMesh()
	if err != nil {
		fmt.Println("Failed to build mesh:", err)
		os.Exit(1)
	}

	fmt.Println("========================================")
	fmt.Println("  CAN Bus Basic Simulation")
	fmt.Println("========================================")
	fmt.Println("Architecture:")
	fmt.Println("  1 bus component forwards every frame to all connected ECUs")
	fmt.Println("  Each ECU processes only frames matching its own ID")
	fmt.Println("  Invalid payloads are reported as corrupted signals")
	fmt.Println()

	handled, err := internal.HandleGraphFlag(fm)
	if err != nil {
		fmt.Println("Failed to generate graph:", err)
		os.Exit(1)
	}
	if handled {
		return
	}

	runCycle := 0

	frames := signal.NewGroup(
		CanFrame{Id: 0, Data: []byte("ignition-start")},
		CanFrame{Id: 2, Data: []byte("impact-detected-front-left")},
		CanFrame{Id: 1, Data: []byte("deploy-airbag")},
		CanFrame{Id: 3, Data: []byte("lock-door")},
		"electrical noise",
		CanFrame{Id: 3, Data: []byte("unlock-door")},
		CanFrame{Id: 0, Data: []byte("rpm-update:3500")},
		"faulty transceiver",
		CanFrame{Id: 0, Data: []byte("engine-temp:90C")},
		CanFrame{Id: 1, Data: []byte("airbag-status:ok")},
		CanFrame{Id: 2, Data: []byte("sensor-selfcheck:pass")},
		CanFrame{Id: 3, Data: []byte("lock-status:locked")},
	)
	fmt.Printf("Injecting %d CAN frames into the bus...\n", frames.Len())
	fmt.Println()

	for sig := range frames.All() {
		if err = fm.ComponentByName(componentBus).InputByName(portIn).PutSignals(sig); err != nil {
			break
		}

		fm.Logger().Info("run started", "run", runCycle)

		if _, err = fm.Run(context.Background()); err != nil {
			break
		}

		time.Sleep(delayBetweenFrames)
		runCycle++
	}
	if err != nil {
		fmt.Println("Error running mesh:", err)
		os.Exit(1)
	}

	fmt.Println()
	fmt.Println("========================================")
	fmt.Println("  Simulation Complete")
	fmt.Println("========================================")
	fmt.Println()
}

func getMesh() (*fmesh.FMesh, error) {
	canNodes := []string{
		"engine-ecu",
		"airbag-ecu",
		"crash-sensor-front-left",
		"door-lock-actuator-rear-left",
		"obd",
	}

	fm, err := fmesh.New("can_bus_sim_v0",
		fmesh.WithErrorHandlingStrategy(fmesh.StopOnFirstErrorOrPanic),
		fmesh.WithLogger(slog.New(slog.NewTextHandler(os.Stdout, nil))),
	)
	if err != nil {
		return nil, fmt.Errorf("new mesh: %w", err)
	}

	bus, err := getBus()
	if err != nil {
		return nil, fmt.Errorf("bus: %w", err)
	}
	if err := fm.AddComponents(bus); err != nil {
		return nil, fmt.Errorf("add bus: %w", err)
	}

	for id, name := range canNodes {
		canNode, err := getNode(name, id)
		if err != nil {
			return nil, fmt.Errorf("node %s: %w", name, err)
		}

		if err := canNode.OutputByName(portOut).PipeTo(fm.ComponentByName(componentBus).InputByName(portIn)); err != nil {
			return nil, fmt.Errorf("pipe %s→bus: %w", name, err)
		}
		if err := fm.ComponentByName(componentBus).OutputByName(portOut).PipeTo(canNode.InputByName(portIn)); err != nil {
			return nil, fmt.Errorf("pipe bus→%s: %w", name, err)
		}
		if err := fm.AddComponents(canNode); err != nil {
			return nil, fmt.Errorf("add %s: %w", name, err)
		}
	}

	return fm, nil
}

func getBus() (*component.Component, error) {
	return component.New(componentBus,
		component.WithInputs(portIn),
		component.WithOutputs(portOut),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) error {
			return port.ForwardSignals(ctx, this.InputByName(portIn), this.OutputByName(portOut))
		}),
	)
}

func getNode(name string, id int) (*component.Component, error) {
	return component.New(name,
		component.WithInitialState(func(state component.State) {
			state.Set(stateNodeId, id)
		}),
		component.WithInputs(portIn),
		component.WithOutputs(portOut),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) error {
			myId, err := this.State().GetTyped[int](stateNodeId)
			if err != nil {
				return err
			}
			validFrames := make([]CanFrame, 0)

			for sig := range this.InputByName(portIn).Signals().All() {
				canFrame, err := sig.As[CanFrame]()
				if err != nil {
					this.Logger().WarnContext(ctx, "invalid frame received, skipping", "payload", sig.Payload(), "error", err)
					if err := this.OutputByName(portOut).PutSignals(
						signal.New(
							CanFrame{
								Id:   4,
								Data: fmt.Appendf(nil, "register corrupted signal: %v", sig.Payload()),
							}).WithMetaMany(
							map[string]string{
								"from":       this.Name(),
								"detectedAt": time.Now().Format(time.RFC3339Nano),
							}),
					); err != nil {
						return err
					}
					continue
				}

				if canFrame.Id != myId {
					this.Logger().InfoContext(ctx, "frame id mismatch", "expected", myId, "got", canFrame.Id)
					continue
				}

				validFrames = append(validFrames, canFrame)
			}

			if len(validFrames) == 0 {
				return nil
			}

			for _, frame := range validFrames {
				this.Logger().InfoContext(ctx, "processing data", "data", string(frame.Data))
			}

			return nil
		}),
	)
}
