package controller

import (
	"context"
	"fmt"

	"github.com/hovsep/fmesh-examples/simulation/sim"
	"github.com/hovsep/fmesh-examples/simulation/sim/command"
	"github.com/hovsep/fmesh-examples/simulation/sim/mathx"
	"github.com/hovsep/fmesh-examples/simulation/sim/simtime"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/meta"
	"github.com/hovsep/fmesh/signal"
)

// Mental stimulus command verb. "emotion:stimulus" applies a one-off emotional
// event; its lasting effect is what this controller models.
const VerbStimulus = "stimulus"

// Mental controller state.
const (
	// Arousal is how activated the mind is, 0 (calm) to 1 (panic). It decays
	// back toward calm on its own.
	Arousal string = "arousal"
	// Valence is how pleasant the current mood is, -1 (dread) to +1 (joy). It
	// decays back toward neutral.
	Valence string = "valence"
)

// Scalar names on the stimulus command and the emitted mental load signal.
const (
	ScalarArousal = "arousal"
	ScalarValence = "valence"
)

const (
	// A stimulus fades over minutes rather than instantly, which is what makes a
	// fright still felt a little while later.
	arousalHalfLifeSec = 120.0
	valenceHalfLifeSec = 300.0

	maxArousal = 1.0
	minValence = -1.0
	maxValence = 1.0
)

// GetMental returns the mental stress controller.
//
// It holds the emotional weather: a stimulus pushes arousal and valence, and both
// relax back toward calm neutrality as simulated time passes.
func GetMental() (*component.Component, error) {
	c, err := component.New("controller:mental_stress",
		component.WithDescription("Turns emotional stimuli into a decaying mental load"),
		component.WithInputs(sim.TimePort, sim.ControlPort),
		component.WithOutputs("mental_load"),
		component.WithActivationFunc(component.Sequential(
			acceptStimulusCommands,
			emitMentalLoad,
		)),
		component.WithInitialState(func(state component.State) {
			state.Set(Arousal, 0.0)
			state.Set(Valence, 0.0)
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("controller:mental_stress: %w", err)
	}
	return c, nil
}

func acceptStimulusCommands(_ context.Context, this *component.Component) error {
	return command.ForEach(this, sim.ControlPort, func(name string, args *meta.Meta) error {
		if command.Verb(name) != VerbStimulus {
			this.Logger().Warn("unknown emotion command", "command", name)
			return nil
		}

		// Stimuli add to the current mood rather than replacing it, so two
		// frights land harder than one.
		this.State().Update(Arousal, func(v any) any {
			return mathx.Clamp(v.(float64)+args.ValueOrDefault(ScalarArousal, 0.0), 0, maxArousal)
		})
		this.State().Update(Valence, func(v any) any {
			return mathx.Clamp(v.(float64)+args.ValueOrDefault(ScalarValence, 0.0), minValence, maxValence)
		})
		return nil
	})
}

func emitMentalLoad(_ context.Context, this *component.Component) error {
	tick := this.InputByName(sim.TimePort).Signals().First()
	if tick == nil {
		return nil
	}

	dt, err := simtime.TickDurationInSec(tick)
	if err != nil {
		return fmt.Errorf("mental controller tick: %w", err)
	}

	arousal, err := this.State().GetTyped[float64](Arousal)
	if err != nil {
		return err
	}
	arousal = mathx.DecayToward(arousal, 0, dt, arousalHalfLifeSec)
	valence, err := this.State().GetTyped[float64](Valence)
	if err != nil {
		return err
	}
	valence = mathx.DecayToward(valence, 0, dt, valenceHalfLifeSec)
	this.State().Set(Arousal, arousal)
	this.State().Set(Valence, valence)

	return this.OutputByName("mental_load").PutSignals(
		signal.New(arousal).
			WithMeta("category", "load").
			WithMeta(ScalarArousal, arousal).
			WithMeta(ScalarValence, valence),
	)
}
