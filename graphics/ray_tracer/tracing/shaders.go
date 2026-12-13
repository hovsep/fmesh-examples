package tracing

import (
	"context"

	"github.com/hovsep/fmesh-examples/graphics/ray_tracer/common"
	"github.com/hovsep/fmesh-examples/graphics/ray_tracer/render"
	"github.com/hovsep/fmesh/component"
)

// GetShaders returns the components, one per chain, in chain order, converting hits into color
// contributions. Reflective hits spawn a secondary wave which is looped back
// into the chain's intersector.
//
// While bounce < render.MaxBounces the shader always emits the secondary wave,
// even an empty one, so every tile produces a deterministic number of waves
// and the accumulator knows when a tile is complete
func GetShaders() []*component.Component {
	shaders := make([]*component.Component, 0, common.NumChains)
	for i := range common.NumChains {
		shaders = append(shaders, common.Must(component.New(common.WorkerName("shader", i),
			component.WithDescription("Shades hits and spawns the reflected wave"),
			component.WithInputs(common.PortIn, common.PortLightIn),
			component.WithOutputs(common.PortContribsOut, common.PortSecondaryOut),
			component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
				adoptLight(this)
				light := lightFromState(this)

				for sig := range this.InputByName(common.PortIn).Signals().All() {
					bounce := common.ScalarInt(sig, common.ScalarBounce)
					hits, err := sig.As[[]render.HitResult]()
					if err != nil {
						return err
					}
					contribs, secondaries := render.Shade(light, hits, bounce)

					err = this.OutputByName(common.PortContribsOut).PutSignals(
						sig.MapPayload(func(any) any { return contribs }))
					if err != nil {
						return err
					}

					if bounce >= render.MaxBounces {
						continue
					}
					err = this.OutputByName(common.PortSecondaryOut).PutSignals(
						sig.MapPayload(func(any) any { return secondaries }).
							WithMeta(common.ScalarBounce, float64(bounce+1)))
					if err != nil {
						return err
					}
				}
				return nil
			}),
		)))
	}
	return shaders
}
