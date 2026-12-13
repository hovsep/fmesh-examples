package main

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGridConverges(t *testing.T) {
	const n, rounds = 6, 200
	fm, err := newGrid(n, rounds, false)
	require.NoError(t, err)

	r, err := run(fm, n)
	require.NoError(t, err)

	assert.Equal(t, n*n, r.components)
	assert.Equal(t, 4*n*n, r.pipes)
	assert.Equal(t, rounds+1, r.cycles, "rounds busy cycles and one idle cycle")
	assert.Equal(t, rounds*n*n, r.activations)
	assert.InDelta(t, 1.0, r.minV, 1e-6, "every cell drifts to the mean")
	assert.InDelta(t, 1.0, r.maxV, 1e-6)
}

// The averaging keeps the grid's total: with few rounds the values are spread
// but still sum to n*n.
func TestTotalIsKept(t *testing.T) {
	const n, rounds = 5, 4
	for _, unlimited := range []bool{false, true} {
		fm, err := newGrid(n, rounds, unlimited)
		require.NoError(t, err)
		_, err = run(fm, n)
		require.NoError(t, err)

		total := 0.0
		for c := range fm.Components().All() {
			v, err := c.State().GetTyped[float64](stateV)
			require.NoError(t, err)
			total += v
		}
		assert.InDelta(t, float64(n*n), total, 1e-9)
	}
}

func TestBadSize(t *testing.T) {
	_, err := newGrid(0, 1, false)
	require.Error(t, err)
}

// go test -run '^$' -bench . -benchmem ./patterns/stress_grid/ | benchstat
func BenchmarkGrid(b *testing.B) {
	for _, n := range []int{10, 30, 100} {
		for _, unlimited := range []bool{false, true} {
			name := fmt.Sprintf("n=%d/pool", n)
			if unlimited {
				name = fmt.Sprintf("n=%d/unlimited", n)
			}
			b.Run(name, func(b *testing.B) {
				for b.Loop() {
					b.StopTimer()
					fm, err := newGrid(n, 10, unlimited)
					if err != nil {
						b.Fatal(err)
					}
					b.StartTimer()
					if _, err := run(fm, n); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
