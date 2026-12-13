package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnswers(t *testing.T) {
	fm, err := newMesh()
	require.NoError(t, err)

	res, err := resolve(fm, 0, map[string][]string{
		"alice": {"www.example.com", "nope.example.com", "api.example.com"},
		"bob":   {"example.com", "example.org"},
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"www.example.com":  "93.184.216.34 (via CNAME example.com)",
		"nope.example.com": "NXDOMAIN",
		"api.example.com":  "93.184.216.80",
	}, res.answers["alice"])
	assert.Equal(t, map[string]string{
		"example.com": "93.184.216.34",
		"example.org": "NXDOMAIN",
	}, res.answers["bob"])
}

// Hops are cycles: a miss walks root, TLD and authoritative server, a hit is
// answered by the resolver at once.
func TestCacheHitIsShorterThanMiss(t *testing.T) {
	fm, err := newMesh()
	require.NoError(t, err)
	q := map[string][]string{"bob": {"example.com"}}

	miss, err := resolve(fm, 0, q)
	require.NoError(t, err)
	// client, then resolver -> root -> resolver -> tld -> resolver -> auth ->
	// resolver -> client, then one idle cycle.
	assert.Equal(t, 10, miss.cycles)

	hit, err := resolve(fm, 299, q)
	require.NoError(t, err)
	assert.Equal(t, 4, hit.cycles, "client, resolver, client, idle")
	assert.Equal(t, "93.184.216.34", hit.answers["bob"]["example.com"])

	expired, err := resolve(fm, 300, q)
	require.NoError(t, err)
	assert.Equal(t, 10, expired.cycles, "the TTL of 300s has run out")
}

// The CNAME expires before its target: only the CNAME is fetched again.
func TestCNAMEExpiresOnItsOwn(t *testing.T) {
	fm, err := newMesh()
	require.NoError(t, err)
	q := map[string][]string{"alice": {"www.example.com"}}

	_, err = resolve(fm, 0, q)
	require.NoError(t, err)
	again, err := resolve(fm, 100, q)
	require.NoError(t, err)
	assert.Equal(t, "93.184.216.34 (via CNAME example.com)", again.answers["alice"]["www.example.com"])
	assert.Equal(t, 10, again.cycles, "one walk for the CNAME, the A record comes from the cache")
}

func TestReferralPicksLongestZone(t *testing.T) {
	root := servers[0]
	kind, next, _ := root.answer("www.example.com")
	assert.Equal(t, kindReferral, kind)
	assert.Equal(t, "tld_com", next)

	kind, _, _ = root.answer("example.net")
	assert.Equal(t, kindNXDomain, kind)

	// Overlapping delegations: the longest zone wins, whatever order the map
	// is ranged in, so ask many times.
	s := server{name: "s", delegations: map[string]string{"com": "x", "example.com": "y"}}
	for range 50 {
		_, next, _ = s.answer("www.example.com")
		require.Equal(t, "y", next)
		_, next, _ = s.answer("example.com")
		require.Equal(t, "y", next, "a zone's own name is in the zone")
		_, next, _ = s.answer("notexample.com")
		require.Equal(t, "x", next, "a suffix match must start at a label")
	}
}

func TestCNAMELoopIsCaught(t *testing.T) {
	l := &lookup{name: "a"}
	require.NoError(t, l.follow("b"))
	require.ErrorIs(t, l.follow("a"), errCNAMELoop)
}

func TestCNAMELoopGivesServfail(t *testing.T) {
	fm, err := newMesh()
	require.NoError(t, err)

	res, err := resolve(fm, 0, map[string][]string{"alice": {"loop.example.com"}})
	require.NoError(t, err)
	assert.Equal(t, "SERVFAIL (CNAME loop)", res.answers["alice"]["loop.example.com"])
}
