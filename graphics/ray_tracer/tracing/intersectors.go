package tracing

import (
	"context"

	"github.com/hovsep/fmesh-examples/graphics/ray_tracer/common"
	"github.com/hovsep/fmesh-examples/graphics/ray_tracer/render"
	"github.com/hovsep/fmesh/component"
)

// GetIntersectors returns the components, one per chain, in chain order, finding scene
// intersections for a wave of rays. Each one receives both the primary wave
// (from its raygen) and the reflected waves (looped back from its shader)
func GetIntersectors() []*component.Component {
	intersectors := make([]*component.Component, 0, common.NumChains)
	for i := range common.NumChains {
		intersectors = append(intersectors, common.Must(component.New(common.WorkerName("intersector", i),
			component.WithDescription("Intersects a wave of rays with the geometry"),
			component.WithInputs(common.PortIn, common.PortGeometryIn),
			component.WithOutputs(common.PortOut),
			component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
				if err := adoptGeometry(this); err != nil {
					return err
				}
				geometry := geometryFromState(this)

				return this.OutputByName(common.PortOut).PutSignalGroups(
					this.InputByName(common.PortIn).Signals().MapPayloads(func(p any) any {
						return geometry.IntersectAll(p.([]render.WeightedRay))
					}))
			}),
		)))
	}
	return intersectors
}
