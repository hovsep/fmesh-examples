package bus

import (
	"context"
	"fmt"

	"github.com/hovsep/fmesh-examples/simulation/can_bus/advanced/can/common"
	"github.com/hovsep/fmesh-examples/simulation/can_bus/advanced/can/controller"
	"github.com/hovsep/fmesh-examples/simulation/can_bus/advanced/can/physical"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

const (
	stateKeyControllerStates   = "ctl_states"      // Set of all received states
	stateKeyObservedIdleCycles = "bus_idle_cycles" // For how many cycles the bus was passive-idle (not producing a pair of voltages)
	triggerBusAfterIdleCycles  = 3 + 1             // If the bus is idle for 4 (signal propagation distance from bus to MCU in cycles + 1) consecutive cycles, request a recessive bit (simulates passive resistors pulling the lines)
	stopBusAfterIdleCycles     = 11 + 1            // If the bus remains idle for 12 (11 signals are needed for controller to start arbitration) consecutive cycles, stop watchdog self-activation to allow the bus to stop naturally)
)

func newWatchdog(name string) (*component.Component, error) {
	watchdog, err := component.New(name,
		component.WithDescription("Simulates terminal resistors and halts the bus when all nodes are idle"),
		component.WithInputs(
			common.PortControllerState, // Each CAN node sends it's current state here
			common.PortCANL,            // Current voltage on bus low wire
			common.PortCANH,            // Current voltage on bus high wire
			common.PortSelfActivation,  // Non-parametrized (dummy) feedback-loop, so watchdog is activated in each cycle once fired
		),
		component.WithOutputs(
			portRecessiveBitRequest, // Control signal to bus, in order to drive the bus recessive (simulate terminal resistors effect)
			common.PortSelfActivation,
		),
		component.WithInitialState(func(state component.State) {
			state.Set(stateKeyControllerStates, make(controller.StateMap))
			state.Set(stateKeyObservedIdleCycles, 0)
		}),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) error {
			ctlStates, err := this.State().GetTyped[controller.StateMap](stateKeyControllerStates)
			if err != nil {
				return err
			}
			idleCycleCount, err := this.State().GetTyped[int](stateKeyObservedIdleCycles)
			if err != nil {
				return err
			}

			if this.InputByName(common.PortControllerState).HasSignals() {

				for sig := range this.InputByName(common.PortControllerState).Signals().All() {
					ctlStateMap, err := sig.As[controller.StateMap]()
					if err != nil {
						return err
					}
					ctlStates = ctlStates.MergeFrom(ctlStateMap)
				}

				this.State().Set(stateKeyControllerStates, ctlStates)
			}

			currentL := this.InputByName(common.PortCANL).Signals().FirstPayloadOrDefault(physical.NoVoltage)
			currentH := this.InputByName(common.PortCANH).Signals().FirstPayloadOrDefault(physical.NoVoltage)

			allControllersAreIdle := true
			for _, ctlState := range ctlStates {
				if ctlState != controller.StateIdle {
					allControllersAreIdle = false
					break
				}
			}

			if currentL+currentH == physical.NoVoltage {
				this.State().Set(stateKeyObservedIdleCycles, idleCycleCount+1)
			} else {
				this.State().Set(stateKeyObservedIdleCycles, 0)
			}

			if !allControllersAreIdle && idleCycleCount >= triggerBusAfterIdleCycles {
				this.State().Set(stateKeyObservedIdleCycles, 0)
				this.Logger().InfoContext(ctx, "bus is idle, requesting 1 recessive bit", "idle_cycles", idleCycleCount)
				return this.OutputByName(portRecessiveBitRequest).PutSignals(signal.New(1))
			}

			if allControllersAreIdle && idleCycleCount >= stopBusAfterIdleCycles {
				this.Logger().InfoContext(ctx, "all controllers are idle, letting the bus stop naturally")
				return nil
			}

			return this.OutputByName(common.PortSelfActivation).PutSignals(signal.New(true))
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("watchdog %s: %w", name, err)
	}

	if err := watchdog.OutputByName(common.PortSelfActivation).PipeTo(watchdog.InputByName(common.PortSelfActivation)); err != nil {
		return nil, fmt.Errorf("pipe self-activation %s: %w", name, err)
	}

	return watchdog, nil
}
