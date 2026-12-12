package can

import (
	"context"
	"errors"
	"fmt"

	"github.com/hovsep/fmesh-examples/simulation/can_bus/advanced/can/codec"
	"github.com/hovsep/fmesh-examples/simulation/can_bus/advanced/can/common"
	"github.com/hovsep/fmesh-examples/simulation/can_bus/advanced/can/physical"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

// NewTransceiver creates a stateless CAN transceiver component
// which converts bits to voltage and vice versa
func NewTransceiver(unitName string) (*component.Component, error) {
	c, err := component.New("can_transceiver-"+unitName,
		component.WithInputs(common.PortCANTx, common.PortCANH, common.PortCANL),  // Bits in (write to bus), voltage in (read from bus)
		component.WithOutputs(common.PortCANRx, common.PortCANH, common.PortCANL), // Bits out (read from bus), voltage out (write to bus)
		component.WithLogger(common.NewNoopLogger()),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) error {
			err := handleTxPath(ctx, this)
			if err != nil {
				return fmt.Errorf("failed to handle tx path: %w", err)
			}

			err = handleRxPath(ctx, this)
			if err != nil {
				return fmt.Errorf("failed to handle rx path: %w", err)
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("transceiver %s: %w", unitName, err)
	}
	return c, nil
}

// Write path: transceiver -> bus
func handleTxPath(ctx context.Context, this *component.Component) error {
	for sig := range this.InputByName(common.PortCANTx).Signals().All() {
		bit, ok := sig.Payload().(codec.Bit)
		if !ok {
			this.Logger().WarnContext(ctx, "received corrupted bit", "payload", sig.Payload())
		}

		// High impedance by default (recessive bit)
		resultingLVoltage, resultingHVoltage := physical.RecessiveVoltage, physical.RecessiveVoltage

		if bit == codec.ProtocolDominantBit {
			// Drive dominant
			resultingLVoltage, resultingHVoltage = physical.DominantLowVoltage, physical.DominantHighVoltage
		}

		if err := this.OutputByName(common.PortCANL).PutSignals(signal.New(resultingLVoltage)); err != nil {
			return err
		}
		if err := this.OutputByName(common.PortCANH).PutSignals(signal.New(resultingHVoltage)); err != nil {
			return err
		}

		this.Logger().DebugContext(ctx, "convert bit to voltages", "bit", bit, "low", resultingLVoltage, "high", resultingHVoltage)
	}
	return nil
}

// Read path: transceiver <- bus (exactly one bit)
func handleRxPath(ctx context.Context, this *component.Component) error {
	if this.InputByName(common.PortCANL).HasSignals() && this.InputByName(common.PortCANH).HasSignals() {
		vLow, err := this.InputByName(common.PortCANL).Signals().FirstPayload()
		if err != nil {
			return errors.New("failed to read voltage from L")
		}

		vHigh, err := this.InputByName(common.PortCANH).Signals().FirstPayload()
		if err != nil {
			return errors.New("failed to read voltage from H")
		}

		if vLow == nil || vHigh == nil {
			return errors.New("received invalid voltage")
		}

		bitRead := physical.VoltageToBit(vLow.(physical.Voltage), vHigh.(physical.Voltage))
		this.Logger().DebugContext(ctx, "convert voltages to bit", "low", vLow, "high", vHigh, "bit", bitRead)
		return this.OutputByName(common.PortCANRx).PutSignals(signal.New(bitRead))
	}
	return nil
}
