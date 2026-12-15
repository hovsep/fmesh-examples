package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCountsSurviveANewMesh(t *testing.T) {
	dir := t.TempDir()

	fm, err := getMesh(dir)
	require.NoError(t, err)
	_, err = visit(fm, []string{"alice", "bob", "alice"})
	require.NoError(t, err)

	// A new mesh on the same directory stands for the next process
	fm, err = getMesh(dir)
	require.NoError(t, err)
	report, err := visit(fm, []string{"bob"})
	require.NoError(t, err)
	assert.Equal(t,
		"  alice    2 visit(s)\n"+
			"  bob      2 visit(s)\n"+
			"  total    4\n",
		report)
}

func TestFailedBatchIsNotKept(t *testing.T) {
	dir := t.TempDir()

	fm, err := getMesh(dir)
	require.NoError(t, err)
	_, err = visit(fm, []string{"alice"})
	require.NoError(t, err)

	fm, err = getMesh(dir)
	require.NoError(t, err)
	_, err = visit(fm, []string{"carol", ""})
	require.ErrorIs(t, err, errEmptyName)

	fm, err = getMesh(dir)
	require.NoError(t, err)
	report, err := visit(fm, []string{"alice"})
	require.NoError(t, err)
	assert.Equal(t,
		"  alice    2 visit(s)\n"+
			"  total    2\n",
		report)
}
