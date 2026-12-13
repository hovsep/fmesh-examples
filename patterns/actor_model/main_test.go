package main

import (
	"testing"

	"github.com/hovsep/fmesh/signal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bodies maps "from type" to the payload of every message that reached the outbox.
func bodies(msgs []*signal.Signal) map[string]any {
	out := map[string]any{}
	for _, m := range msgs {
		key := m.Meta().ValueOrDefault(metaFrom, "") + " " + m.Meta().ValueOrDefault(metaType, "")
		if c := m.Meta().ValueOrDefault(metaCorr, ""); c != "" {
			key += " " + c
		}
		out[key] = m.Payload()
	}
	return out
}

func TestScenario(t *testing.T) {
	fm, err := newSystem()
	require.NoError(t, err)

	out, _, err := deliver(fm, scenario()...)
	require.NoError(t, err)
	require.Len(t, out, 4)
	got := bodies(out)
	assert.Equal(t, "t1: 30 from alice to bob", got["teller transfer done"])
	assert.Contains(t, got["supervisor restarting"], "bob: component returned an error: deposit: signal payload is string, not int")

	failed := []string{}
	for _, m := range out {
		if m.Meta().ValueOrDefault(metaType, "") == "transfer failed" {
			body, err := m.As[string]()
			require.NoError(t, err)
			failed = append(failed, body)
		}
	}
	assert.ElementsMatch(t, []string{
		"t2: 500 from bob to alice: insufficient funds",
		"t3: 10 from carol to alice: account frozen",
	}, failed)

	out, _, err = deliver(fm, inspectAll()...)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"alice snapshot inspect alice":           "balance 70, open",
		"bob snapshot inspect bob":               "balance 80, open",
		"carol snapshot inspect carol":           "balance 20, frozen",
		"supervisor snapshot inspect supervisor": "restarts map[bob:1]",
	}, bodies(out))
}

// One hop is two cycles: sender's activation, then the router's.
func TestAskTakesFiveCycles(t *testing.T) {
	fm, err := newSystem()
	require.NoError(t, err)

	out, cycles, err := deliver(fm, message("alice", "inspect", nil).WithMeta(metaReplyTo, outboxName).WithMeta(metaCorr, "q"))
	require.NoError(t, err)
	require.Len(t, out, 1)
	// router, alice, router, outbox, then one idle cycle.
	assert.Equal(t, 5, cycles)
}

func TestBecome(t *testing.T) {
	fm, err := newSystem()
	require.NoError(t, err)
	inspect := message("carol", "inspect", nil).WithMeta(metaReplyTo, outboxName)

	out, _, err := deliver(fm, message("carol", "freeze", nil), inspect)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "balance 20, frozen", out[0].Payload())

	out, _, err = deliver(fm, message("carol", "unfreeze", nil), inspect)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "balance 20, open", out[0].Payload())
}

// An unknown message type is an error, not a panic, and the supervisor still
// hears about it.
func TestUnknownMessageIsReported(t *testing.T) {
	fm, err := newSystem()
	require.NoError(t, err)

	out, _, err := deliver(fm, message("alice", "close", nil))
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Contains(t, out[0].Payload(), `alice (open) cannot handle "close"`)
}

func TestUnknownAddressIsADeadLetter(t *testing.T) {
	fm, err := newSystem()
	require.NoError(t, err)

	out, _, err := deliver(fm,
		message("dave", "inspect", nil),
		message("alice", "inspect", nil).WithMeta(metaReplyTo, outboxName),
	)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"router undeliverable": `inspect to "dave"`,
		"alice snapshot":       "balance 100, open",
	}, bodies(out), "the other message in the same batch is still delivered")
}
