package tracing

import (
	"context"
	"fmt"

	"github.com/hovsep/fmesh-examples/graphics/ray_tracer/common"
	"github.com/hovsep/fmesh-examples/graphics/ray_tracer/render"
	"github.com/hovsep/fmesh/component"
)

// GetAccumulator returns the stateful component summing the contribution
// waves per tile. When a tile's last wave (bounce == MaxBounces) arrives,
// the finished samples are emitted downstream and the tile state is dropped
func GetAccumulator() *component.Component {
	return common.Must(component.New("accumulator",
		component.WithDescription("Sums contribution waves into per-sample colors"),
		component.WithInputs(common.PortIn),
		component.WithOutputs(common.PortOut),
		component.WithInitialState(func(state component.State) {
			state.Set("buffers", map[string][]render.Vec3{})
		}),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			buffers, err := this.State().GetTyped[map[string][]render.Vec3]("buffers")
			if err != nil {
				return err
			}

			for sig := range this.InputByName(common.PortIn).Signals().All() {
				key := fmt.Sprintf("%d/%d",
					common.ScalarInt(sig, common.ScalarFrame), common.ScalarInt(sig, common.ScalarYFrom))
				contribs, err := sig.As[[]render.Contribution]()
				if err != nil {
					return err
				}
				buffers[key] = render.Accumulate(buffers[key], contribs)

				if common.ScalarInt(sig, common.ScalarBounce) < render.MaxBounces {
					continue
				}

				// Last wave of the tile: release the finished samples
				samples := buffers[key]
				delete(buffers, key)
				err = this.OutputByName(common.PortOut).PutSignals(
					sig.MapPayload(func(any) any { return samples }).WithoutMeta(common.ScalarBounce))
				if err != nil {
					return err
				}
			}
			return nil
		}),
	))
}
