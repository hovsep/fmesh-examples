package controller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/hovsep/fmesh-examples/simulation/can_bus/advanced/can/codec"
	"github.com/hovsep/fmesh-examples/simulation/can_bus/advanced/can/common"
	"github.com/hovsep/fmesh/signal"

	"github.com/hovsep/fmesh/component"
)

const (
	stateKeyTxQueue                          = "tx_queue"
	stateKeyRxBuffer                         = "rx_buffer"
	stateKeyControllerState                  = "controller_state"
	stateKeyConsecutiveRecessiveBitsObserved = "consecutive_recessive_observed"
	stateKeyBitsExpected                     = "bits_expected"

	frameFixedPartBits = codec.ProtocolSOFSize + codec.ProtocolIDSize + codec.ProtocolDLCSize
)

var (
	errNoBitOnBus = errors.New("no bit set on bus")
)

// New creates a stateful CAN controller
// which converts frames to bits and vice versa
func New(unitName string) (*component.Component, error) {
	c, err := component.New("can_controller-"+unitName,
		component.WithInputs(common.PortCANTx, common.PortCANRx),                              // Frame in, bits in
		component.WithOutputs(common.PortCANTx, common.PortCANRx, common.PortControllerState), // Bits out, frame out, notify when bus is idle
		component.WithInitialState(func(state component.State) {
			state.Set(stateKeyTxQueue, TxQueue{})
			state.Set(stateKeyRxBuffer, codec.NewBits(0))
			state.Set(stateKeyControllerState, StateIdle)
			state.Set(stateKeyConsecutiveRecessiveBitsObserved, 0)
			state.Set(stateKeyBitsExpected, 0)
		}),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) (err error) {
			defer func() {
				// Report current state to bus watchdog
				ctlState, stateErr := this.State().GetTyped[State](stateKeyControllerState)
				if stateErr != nil {
					err = errors.Join(err, stateErr)
					return
				}
				reportErr := this.OutputByName(common.PortControllerState).PutSignals(signal.New(StateMap{
					this.Name(): ctlState,
				}))
				err = errors.Join(err, reportErr)
			}()

			err = handleIncomingFrames(ctx, this)
			if err != nil {
				return fmt.Errorf("failed to handle incoming frames: %w", err)
			}

			currentBit, err := getCurrentBit(this)
			if err != nil && errors.Is(err, errNoBitOnBus) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("failed to determine current bit on the bus: %w", err)
			}

			return runStateMachine(this, currentBit)
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("controller %s: %w", unitName, err)
	}
	return c, nil
}

// Enqueue new frames coming from MCU
func handleIncomingFrames(ctx context.Context, this *component.Component) error {
	txQueue, err := this.State().GetTyped[TxQueue](stateKeyTxQueue)
	if err != nil {
		return err
	}
	defer func() {
		this.State().Set(stateKeyTxQueue, txQueue)
	}()

	for sig := range this.InputByName(common.PortCANTx).Signals().All() {
		frame, err := sig.As[*codec.Frame]()
		if err != nil {
			return fmt.Errorf("received corrupted frame: %w", err)
		}
		if !frame.IsValid() {
			return errors.New("received corrupted frame")
		}

		frameBits, err := frame.ToBits()
		if err != nil {
			return fmt.Errorf("failed to encode frame to bits: %w", err)
		}

		txQueue = append(txQueue, &TxQueueItem{
			// Add IFS and 1 extra recessive bit
			Buf: codec.NewBitBuffer(frameBits.WithIFS().WithBits(codec.ProtocolRecessiveBit)),
		})
		logger(this).InfoContext(ctx, "got a frame from MCU to send", "frame", frame, "tx_queue_len", len(txQueue))
	}
	return nil
}

func getCurrentBit(this *component.Component) (codec.Bit, error) {
	if !this.InputByName(common.PortCANRx).HasSignals() {
		return codec.ProtocolRecessiveBit, errNoBitOnBus
	}
	if this.InputByName(common.PortCANRx).Signals().Len() > 1 {
		return codec.ProtocolRecessiveBit, errors.New("received more than one bit")
	}
	return this.InputByName(common.PortCANRx).Signals().FirstAs[codec.Bit]()
}

func runStateMachine(this *component.Component, currentBit codec.Bit) error {
	currentState, err := this.State().GetTyped[State](stateKeyControllerState)
	if err != nil {
		return err
	}
	previousState := currentState // Track previous state for first iteration

	for {
		nextState, err := getNextState(this, previousState, currentState, currentBit)
		if err != nil {
			return fmt.Errorf("failed to switch from state: %s error: %w", currentState, err)
		}

		err = handleStateTransition(this, currentState, nextState)
		if err != nil {
			return fmt.Errorf("failed to handle state transition: %s : %w", currentState.To(nextState), err)
		}

		if nextState == currentState {
			// No transitions, exit
			return nil
		} else {
			logger(this).Info("state transition", "transition", currentState.To(nextState))
		}
		previousState = currentState
		currentState = nextState
		this.State().Set(stateKeyControllerState, currentState)
	}
}

func getNextState(this *component.Component, previousState, currentState State, currentBit codec.Bit) (State, error) {
	switch currentState {
	case StateIdle:
		return handleIdleState(this, previousState, currentBit)
	case StateWaitForBusIdle:
		return handleWaitForBusIdleState(this, previousState, currentBit)
	case StateArbitration:
		return handleArbitrationState(this, previousState, currentBit)

	case StateTransmit:
		return handleTransmitState(this, previousState)
	case StateReceive:
		return handleReceiveState(this, previousState, currentBit)
	default:
		return currentState, fmt.Errorf("end up in incorrect state: %v", currentState)
	}
}

func handleIdleState(this *component.Component, previousState State, currentBit codec.Bit) (State, error) {
	txQueue, err := this.State().GetTyped[TxQueue](stateKeyTxQueue)
	if err != nil {
		return previousState, err
	}

	// SOF detected, became passive listener
	if currentBit.IsDominant() {
		return StateReceive, nil
	}

	if len(txQueue) > 0 {
		return StateWaitForBusIdle, nil
	}

	// passive-idle situation: controller does not want to write, there is nothing to read
	return StateIdle, nil
}

func handleWaitForBusIdleState(this *component.Component, previousState State, currentBit codec.Bit) (State, error) {
	// Check if some other node started transmitting
	// SOF detected, became passive listener
	if currentBit.IsDominant() {
		return StateReceive, nil
	}

	// Track consecutive recessive bits
	consecutiveRecessiveBitsObserved, err := this.State().GetTyped[int](stateKeyConsecutiveRecessiveBitsObserved)
	if err != nil {
		return previousState, err
	}
	consecutiveRecessiveBitsObserved++
	this.State().Set(stateKeyConsecutiveRecessiveBitsObserved, consecutiveRecessiveBitsObserved)

	if consecutiveRecessiveBitsObserved > codec.ProtocolEOFSize+codec.ProtocolIFSSize {
		logger(this).Info("bus looks idle", "consecutive_recessive_bits", consecutiveRecessiveBitsObserved)
		// The bus looks idle. It's time to start transmitting
		return StateArbitration, nil
	}
	// Continue waiting
	logger(this).Debug("waiting for more consecutive recessive bits", "consecutive_recessive_bits", consecutiveRecessiveBitsObserved)
	return StateWaitForBusIdle, nil
}

func handleArbitrationState(this *component.Component, previousState State, currentBit codec.Bit) (State, error) {
	txQueue, err := this.State().GetTyped[TxQueue](stateKeyTxQueue)
	if err != nil {
		return previousState, err
	}
	rxBuf, err := this.State().GetTyped[codec.Bits](stateKeyRxBuffer)
	if err != nil {
		return previousState, err
	}
	defer func() {
		this.State().Set(stateKeyRxBuffer, rxBuf)
	}()

	txItem := txQueue[0]

	if txItem.Buf.Available() == 0 {
		return StateArbitration, errors.New("already processed buffer is still in tx-queue")
	}

	// Receive own sent bits (and skip anything before we started writing first bit)
	if txItem.Buf.Offset > 0 {
		rxBuf = rxBuf.WithBits(currentBit)
	}

	// Check if arbitration is won
	rxUnstuffed, err := rxBuf.WithoutStuffing(codec.ProtocolBitStuffingStep)
	if err != nil {
		return StateArbitration, fmt.Errorf("failed to unstuff rx buffer: %w", err)
	}
	if rxUnstuffed.Len() == codec.ProtocolIDSize+1 {
		idReceived := rxUnstuffed[1:]
		txUnstuffed, err := txItem.Buf.Bits.WithoutStuffing(codec.ProtocolBitStuffingStep)
		if err != nil {
			return StateArbitration, fmt.Errorf("failed to unstuff tx buffer: %w", err)
		}
		idTransmitted := txUnstuffed[1 : codec.ProtocolIDSize+1]
		wonArbitration := idReceived.Equals(idTransmitted)
		if wonArbitration {
			logger(this).Info("won arbitration")
			return StateTransmit, nil
		}
	}

	// After first bit is written (as we are checking previous transmitted bit)
	if txItem.Buf.Offset > 1 {
		// Check if arbitration is lost
		if currentBit != txItem.Buf.PreviousBit() {
			// When losing arbitration, we need to fix our RX buffer
			// The issue: we added our own losing bit to RX buffer, but we should have the winning bit
			// Solution: Remove our losing bit and add the winning bit from the bus

			// Remove the last bit (our losing bit) and add the winning bit from the bus
			rxBuf = rxBuf.WithoutLastBit().WithBits(currentBit)

			// Lost arbitration
			if currentBit.IsDominant() && txItem.Buf.PreviousBit().IsRecessive() {
				logger(this).Info("lost arbitration, backing off")
			}

			// Or bus error happened
			if currentBit.IsRecessive() && txItem.Buf.PreviousBit().IsDominant() {
				return StateArbitration, errors.New("bus error, recessive bit won arbitration. backoff")
			}

			txItem.Buf.ResetOffset()                  // Backoff, retry later
			this.State().Set(stateKeyRxBuffer, rxBuf) // Save the corrected RX buffer
			return StateReceive, nil
		}
	}

	txBit := txItem.Buf.NextBit()

	if err := this.OutputByName(common.PortCANTx).PutSignals(signal.New(txBit)); err != nil {
		return StateArbitration, err
	}
	txItem.Buf.IncreaseOffset()

	return StateArbitration, nil
}

func handleReceiveState(this *component.Component, previousState State, currentBit codec.Bit) (State, error) {
	rxBuf, err := this.State().GetTyped[codec.Bits](stateKeyRxBuffer)
	if err != nil {
		return previousState, err
	}
	bitsExpected, err := this.State().GetTyped[int](stateKeyBitsExpected)
	if err != nil {
		return previousState, err
	}

	rxUnstuffed, err := rxBuf.WithoutStuffing(codec.ProtocolBitStuffingStep)
	if err != nil {
		return StateReceive, fmt.Errorf("failed to unstuff rx buffer: %w", err)
	}
	bitsReceived := rxUnstuffed.Len()

	if bitsExpected == 0 {
		// Nothing is received, let's expect the first 16 fixed bits
		bitsExpected = frameFixedPartBits
		this.State().Set(stateKeyBitsExpected, bitsExpected)

		if bitsReceived == 0 {
			logger(this).Debug("receiving the very first bit, must be SOF", "bit", currentBit)
		} else {
			logger(this).Debug("lost the arbitration, receiving next bit", "bit", currentBit, "bits_received", bitsReceived)
		}

	}

	// Check if we just transitioned from arbitration - if so, skip the current bit
	// The current bit was already processed in the arbitration handler
	if previousState == StateArbitration {
		// Don't add the current bit - it was already processed during arbitration loss
	} else {
		rxBuf = rxBuf.WithBits(currentBit)
	}

	rxUnstuffed, err = rxBuf.WithoutStuffing(codec.ProtocolBitStuffingStep)
	if err != nil {
		return StateReceive, fmt.Errorf("failed to unstuff rx buffer: %w", err)
	}
	bitsReceived = rxUnstuffed.Len()

	// All CAN frames begin with 3 fixed-size fields: SOF (1), ID(11) and DLC
	// when we have received enough bits - we decode ID and DLC
	// knowing DLC allows us to know exactly how many data bits we expect
	if bitsReceived >= frameFixedPartBits && bitsReceived == bitsExpected {

		// Decode ID and DLC
		if bitsExpected == frameFixedPartBits {
			idBits := rxUnstuffed[codec.ProtocolSOFSize : codec.ProtocolSOFSize+codec.ProtocolIDSize]
			dlcBits := rxUnstuffed[codec.ProtocolSOFSize+codec.ProtocolIDSize:]
			expectedBytes := dlcBits.ToInt()
			logger(this).Info("decoded id and dlc", "id", idBits, "dlc", dlcBits, "dlc_bytes", expectedBytes)

			// We know the DLC, let's expect the all bits
			this.State().Set(stateKeyBitsExpected, frameFixedPartBits+expectedBytes*8+codec.ProtocolEOFSize)
		} else {
			// Decode data
			logger(this).Info("received all expected data and EOF")
			// Check for valid EOF
			firstEOFBitIndex := rxUnstuffed.Len() - codec.ProtocolEOFSize
			if !rxUnstuffed[firstEOFBitIndex:].AllBitsAre(codec.ProtocolRecessiveBit) {
				return StateReceive, errors.New("received all expected bits, but do not see correct EOF")
			}

			// Assemble CAN frame
			rxFrame, err := codec.FromBits(rxUnstuffed[1:firstEOFBitIndex])
			if err != nil {
				return StateReceive, fmt.Errorf("failed to assemble frame: %w", err)
			}

			logger(this).Info("received frame", "frame", rxFrame)

			if err := this.OutputByName(common.PortCANRx).PutSignals(signal.New(rxFrame)); err != nil {
				return StateReceive, err
			}
			return StateIdle, nil
		}
	}
	this.State().Set(stateKeyRxBuffer, rxBuf)
	return StateReceive, nil
}

func handleTransmitState(this *component.Component, previousState State) (State, error) {
	txQueue, err := this.State().GetTyped[TxQueue](stateKeyTxQueue)
	if err != nil {
		return previousState, err
	}
	defer func() {
		this.State().Set(stateKeyTxQueue, txQueue)
	}()

	txItem := txQueue[0]

	if txItem.Buf.Offset <= codec.ProtocolIDSize {
		return StateTransmit, errors.New("must be in arbitration state")
	}

	// Check if we finished transmitting the buffer
	if txItem.Buf.Available() == 0 {
		logger(this).Info("buffer transmitted, removing it from the queue")

		txQueue = txQueue[1:]
		return StateIdle, nil
	}

	txBit := txItem.Buf.NextBit()
	if err := this.OutputByName(common.PortCANTx).PutSignals(signal.New(txBit)); err != nil {
		return StateTransmit, err
	}
	txItem.Buf.IncreaseOffset()

	return StateTransmit, nil
}

func handleStateTransition(this *component.Component, previousState, nextState State) error {
	switch previousState.To(nextState) {

	// Lost arbitration
	case StateArbitration.To(StateReceive):
		// When losing arbitration, we need to continue receiving the winning frame
		// The bits we collected during arbitration are valid and part of the winning frame
		// Reset expectations to let receive state handle it
		this.State().Set(stateKeyBitsExpected, 0)
		return nil

	// Successfully finished transmitting
	case StateTransmit.To(StateIdle):
		this.State().Set(stateKeyRxBuffer, codec.NewBits(0))
		return nil

	// Wanted to start transmitting, but received SOF
	case StateWaitForBusIdle.To(StateReceive):
		this.State().Set(stateKeyConsecutiveRecessiveBitsObserved, 0)
		return nil

	// When decided to start transmitting
	case StateWaitForBusIdle.To(StateArbitration):
		this.State().Set(stateKeyConsecutiveRecessiveBitsObserved, 0)
		return nil

	// Successfully received a frame
	case StateReceive.To(StateIdle):
		// Clear everything, prepare to receive next frame
		this.State().Set(stateKeyRxBuffer, codec.NewBits(0))
		this.State().Set(stateKeyBitsExpected, 0)
		return nil
	}
	return nil
}

// logger returns the component logger with the current controller state attached
func logger(this *component.Component) *slog.Logger {
	controllerState, _ := this.State().GetTyped[State](stateKeyControllerState)
	return this.Logger().With("state", controllerState)
}
