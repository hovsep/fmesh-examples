package output

import (
	"context"
	"fmt"
	"image"
	"image/gif"
	"os"
	"path/filepath"

	"github.com/hovsep/fmesh-examples/graphics/ray_tracer/common"
	"github.com/hovsep/fmesh/component"
)

// GetEncoder returns the component accumulating paletted frames in its state
// and writing the animated GIF once the last frame arrives
func GetEncoder() *component.Component {
	return common.Must(component.New("encoder",
		component.WithDescription("Accumulates frames and encodes the animated GIF"),
		component.WithInputs(common.PortIn),
		component.WithInitialState(func(state component.State) {
			state.Set("animation", &gif.GIF{})
		}),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			anim, err := this.State().GetTyped[*gif.GIF]("animation")
			if err != nil {
				return err
			}

			for sig := range this.InputByName(common.PortIn).Signals().All() {
				frame, err := sig.As[*image.Paletted]()
				if err != nil {
					return err
				}
				anim.Image = append(anim.Image, frame)
				anim.Delay = append(anim.Delay, common.GifDelay)

				if common.ScalarInt(sig, common.ScalarFrame) < common.TotalFrames-1 {
					continue
				}

				if err := writeAnimation(anim); err != nil {
					return err
				}
			}
			return nil
		}),
	))
}

// writeAnimation encodes the accumulated frames into the output GIF file
func writeAnimation(anim *gif.GIF) error {
	f, err := os.Create(common.OutputFile)
	if err != nil {
		return err
	}
	defer f.Close()

	if err := gif.EncodeAll(f, anim); err != nil {
		return err
	}
	absPath, _ := filepath.Abs(common.OutputFile)
	fmt.Println("Animation written to", absPath)
	return nil
}
