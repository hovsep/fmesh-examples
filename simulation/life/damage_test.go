package main

import (
	"testing"
	"time"

	"github.com/hovsep/fmesh-examples/simulation/life/env/factor"
	"github.com/hovsep/fmesh-examples/simulation/life/plugin/damage"
	"github.com/hovsep/fmesh-examples/simulation/sim/simtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Test_ASingleCigaretteTakesMinutes checks the smoke is spanned, not instant:
// one cigarette is still in the air a minute in, and clears on its own.
//
// The cigarette used to be a process inside the intake controller, metering a
// dose of toxin into the body. It is a mixin in the air now, which is where
// smoke actually is -- so what is asserted is that the room is still smoky, not
// that a controller is still busy.
func Test_ASingleCigaretteTakesMinutes(t *testing.T) {
	t.Parallel() // each test builds its own simulation and shares nothing
	sim := newCommandableSim(t)
	sim.Do("smoke:cigarette")

	gas := simMesh(sim).ComponentByName("air")
	active := func() int {
		mixins, err := gas.State().GetTyped[map[string]float64](factor.StateMixins)
		require.NoError(t, err)
		return len(mixins)
	}

	simtest.RunFor(sim, time.Minute, func() {
		assert.Positive(t, active(), "a cigarette should still be burning after a minute")
	})
	simtest.RunFor(sim, 10*time.Minute, func() {
		assert.Zero(t, active(), "and it should have burned out without anyone clearing it")
	})
}

// Test_DamagePluginAgesEveryOrgan is a structural guard: every organ that should
// carry the damage plugin exposes a damage level, so the Body view and the death
// cascade have something to read for each.
func Test_DamagePluginAgesEveryOrgan(t *testing.T) {
	t.Parallel() // each test builds its own simulation and shares nothing
	sim := newCommandableSim(t)

	for _, name := range []string{
		"organ:brain", "organ:heart", "organ:diaphragm",
		"organ:lung_left", "organ:lung_right", "organ:kidney",
	} {
		c := organComp(t, sim, name)
		// A freshly built organ is undamaged but has the plugin (Failed is defined).
		assert.False(t, damage.Failed(c), "%s should start healthy", name)
		assert.Equal(t, 0.0, damage.Level(c), "%s should start at zero damage", name)
	}
}
