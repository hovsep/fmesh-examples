package main

import (
	"testing"

	"github.com/hovsep/fmesh-hub/plugins/feed"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadingsFedWhileRunning(t *testing.T) {
	ch := make(chan feed.Message, 16)
	fm, err := getMesh(ch)
	require.NoError(t, err)

	go sendReadings(ch, []string{"kitchen=20", "garage=10", "kitchen=bad", "kitchen=24"}, 0)

	report, err := run(fm)
	require.NoError(t, err)
	assert.Equal(t,
		"  garage       1 reading(s), avg 10.0, max 10.0\n"+
			"  kitchen      2 reading(s), avg 22.0, max 24.0\n",
		report)
}

func TestStopEndsTheRunWithoutReadings(t *testing.T) {
	ch := make(chan feed.Message, 1)
	fm, err := getMesh(ch)
	require.NoError(t, err)

	go sendReadings(ch, nil, 0)

	report, err := run(fm)
	require.NoError(t, err)
	assert.Empty(t, report)
}
