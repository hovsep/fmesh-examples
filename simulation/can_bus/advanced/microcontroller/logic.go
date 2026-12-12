package microcontroller

import (
	"context"
	"errors"
	"fmt"

	"github.com/hovsep/fmesh-examples/simulation/can_bus/advanced/can/codec"
	"github.com/hovsep/fmesh-examples/simulation/can_bus/advanced/can/common"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

// ReqHandler is the function that accepts request and provides response
type ReqHandler func(mode AddressingMode, request *ISOTPMessage, mcu *component.Component) (*ISOTPMessage, error)

// ParamsMap maps parameter IDs to respective handler
type ParamsMap map[ParameterID]ReqHandler

// ServiceMap maps services to supported parameters
type ServiceMap map[ServiceID]ParamsMap

// LogicMap maps addressing modes to allowed services
type LogicMap map[AddressingMode]ServiceMap

// LogicDescriptor contains the whole MCU behavior
type LogicDescriptor struct {
	PhysicalAddress uint32
	Table           LogicMap
}

func (ld LogicDescriptor) ToActivationFunc() component.ActivationFunc {
	af := func(ctx context.Context, this *component.Component) error {
		for sig := range this.InputByName(common.PortCANRx).Signals().All() {
			frame, ok := sig.Payload().(*codec.Frame)
			if !ok {
				return errors.New("failed to cast payload to CAN frame")
			}

			isoReq, err := NewISOTPMessage().FromCANFrame(frame)
			if err != nil {
				return fmt.Errorf("failed to parse ISO-TP message: %w", err)
			}

			addressingMode := PhysicalAddressing

			if frame.Id == FunctionalRequestID {
				addressingMode = FunctionalAddressing
			}
			this.Logger().InfoContext(ctx, "received ISO-TP request",
				"addressing_mode", addressingMode,
				"req_address", fmt.Sprintf("0x%02X", frame.Id),
				"sid", fmt.Sprintf("0x%02X(%s)", isoReq.ServiceID, isoReq.ServiceID.ToString()),
				"pid", fmt.Sprintf("0x%02X(%s)", isoReq.PID, isoReq.PID.ToString()),
			)

			if addressingMode == PhysicalAddressing && frame.Id != ld.PhysicalAddress {
				this.Logger().InfoContext(ctx, "skipping request: frame ID does not match physical address",
					"frame_id", fmt.Sprintf("0x%03X", frame.Id),
					"physical_address", fmt.Sprintf("0x%02X", ld.PhysicalAddress),
					"addressing_mode", addressingMode,
				)
				continue
			}

			services, ok := ld.Table[addressingMode]
			if !ok {
				return errors.New("addressing mode is not supported")
			}

			params, ok := services[isoReq.ServiceID]
			if !ok {
				return errors.New("service is not supported")
			}

			reqHandler, ok := params[isoReq.PID]
			if !ok {
				this.Logger().InfoContext(ctx, "skipping request: parameter is not supported", "pid", fmt.Sprintf("0x%02X(%s)", isoReq.PID, isoReq.PID.ToString()))
				continue
			}

			isoResp, err := reqHandler(addressingMode, isoReq, this)
			if err != nil {
				return fmt.Errorf("failed to apply MCU logic: %w", err)
			}

			// Only single-frame responses are supported, so any data that does not fit will be truncated
			respCANFrame, err := isoResp.ToCANFrame(ld.PhysicalAddress + ResponseAddressOffset)
			if err != nil {
				return fmt.Errorf("failed to convert ISOTP to CAN frame: %w", err)
			}
			if err := this.OutputByName(common.PortCANTx).PutSignals(signal.New(respCANFrame)); err != nil {
				return err
			}
			this.Logger().InfoContext(ctx, "sending ISO-TP response",
				"addressing_mode", addressingMode,
				"resp_address", fmt.Sprintf("0x%03X", respCANFrame.Id),
				"sid", fmt.Sprintf("0x%02X", isoResp.ServiceID),
				"pid", fmt.Sprintf("0x%02X", isoResp.PID),
			)
		}

		return nil
	}

	return af
}
