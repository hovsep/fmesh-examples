package main

import "strings"

// Record kinds, carried in the "kind" metadata of a response.
const (
	kindA        = "A"
	kindCNAME    = "CNAME"
	kindReferral = "referral" // "ask that server instead"
	kindNXDomain = "NXDOMAIN"
)

type record struct {
	kind  string // kindA or kindCNAME
	value string // address, or the canonical name
	ttl   int    // seconds
}

// server is what a name server knows: records it answers for itself, and
// zones it delegates to another server. Real DNS has a lot more; this is the
// smallest thing that shows referral as routing.
type server struct {
	name        string
	records     map[string]record
	delegations map[string]string // zone suffix -> server component
}

// The whole simulated internet: one root, two TLD servers, one authoritative
// server for example.com.
var servers = []server{
	{
		name:        "root",
		delegations: map[string]string{"com": "tld_com", "org": "tld_org"},
	},
	{
		name:        "tld_com",
		delegations: map[string]string{"example.com": "ns_example"},
	},
	{
		name: "tld_org", // delegates nothing: every .org name is NXDOMAIN
	},
	{
		name: "ns_example",
		records: map[string]record{
			"example.com":     {kind: kindA, value: "93.184.216.34", ttl: 300},
			"www.example.com": {kind: kindCNAME, value: "example.com", ttl: 60},
			"api.example.com": {kind: kindA, value: "93.184.216.80", ttl: 30},
			// A misconfigured pair, to show what the resolver does with a loop.
			"loop.example.com":  {kind: kindCNAME, value: "loop2.example.com", ttl: 60},
			"loop2.example.com": {kind: kindCNAME, value: "loop.example.com", ttl: 60},
		},
	},
}

// rootServer is where every lookup that misses the cache starts.
const rootServer = "root"

// answer is what server s replies to a query for name.
func (s server) answer(name string) (kind, value string, ttl int) {
	if r, ok := s.records[name]; ok {
		return r.kind, r.value, r.ttl
	}
	// The longest delegated zone that name falls in.
	best := ""
	for zone := range s.delegations {
		if (name == zone || strings.HasSuffix(name, "."+zone)) && len(zone) > len(best) {
			best = zone
		}
	}
	if best != "" {
		return kindReferral, s.delegations[best], 0
	}
	return kindNXDomain, "", negativeTTL
}

// negativeTTL is how long a "does not exist" answer is cached.
const negativeTTL = 30
