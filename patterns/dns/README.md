# DNS

A simplistic DNS service as a mesh. Teaching first: no sockets, no wire format, queries are
signals. Two clients ask a recursive resolver for a handful of names; the resolver answers from
its cache or walks the chain root → TLD → authoritative server, one hop per cycle.

The same questions are asked three times, at simulated times 0, 10 and 100 seconds. The first run
walks the whole chain. The second is answered by the resolver's cache. By the third some TTLs have
run out: the `www.example.com` CNAME (60 s) and the NXDOMAIN answers (30 s) are fetched again,
while the `example.com` address (300 s) still comes from the cache.

```
t=  0s  16 cycles
  alice www.example.com    93.184.216.34 (via CNAME example.com)
  alice nope.example.com   NXDOMAIN
  bob   example.com        93.184.216.34
  bob   example.org        NXDOMAIN

t= 10s  4 cycles
  ...
```

## Mapping

| DNS concept | In the mesh |
|---|---|
| Query | A signal; `name` in metadata, plus `client` from a client or `id` from the resolver, and the simulated clock in `now` |
| Response | A signal with the same `id`; the answer (an address, a CNAME target, the next server, or nothing) as payload, `kind` (`A`, `CNAME`, `referral`, `NXDOMAIN`) and `ttl` in metadata |
| Clients `alice`, `bob` | Components that send their questions and keep the answers in state |
| Recursive resolver | One component; it forwards a query down the chain, one hop per cycle |
| Cache | Resolver state: name → answer + expiry; a hit answers in the same activation |
| Root / TLD servers | Components that answer with a referral to the next server |
| Authoritative server `ns_example` | A component holding the `example.com` zone (a small map in `zones.go`) |

## How it works

- **Referral as routing.** The resolver has one output per server (`to_root`, `to_tld_com`, ...)
  and one per client. A `referral` response names the next server, and the resolver puts the
  query on that output. A server never talks to another server.
- **Request/response by id.** The resolver keeps every open lookup in its state under a fresh id
  (`q1`, `q2`, ...) and matches responses by that id.
- **CNAME.** A CNAME answer is cached and the lookup continues with the target name, from the
  cache if it can, otherwise from the root. The client gets the address and the chain it went
  through. A loop (`loop.example.com` ↔ `loop2.example.com` in the zone) gives `SERVFAIL`.
- **NXDOMAIN** comes from whichever server has no record and no delegation: `ns_example` for
  `nope.example.com`, `tld_org` for `example.org`. It is cached for 30 s.
- **Latency is visible: hops are cycles.** A miss for `example.com` takes 10 cycles (client,
  three round trips, reply, client, one idle cycle to stop); a cache hit takes 4.

Not modelled: caching referrals (a real resolver would skip the root on the second miss), record
types other than A and CNAME, retries and timeouts.

`main_test.go` checks the answers, NXDOMAIN, CNAME resolution, a hit vs a miss vs an expired TTL in
cycles, a CNAME expiring before its target, and the longest-zone referral.

## Run

```bash
go run .

# Write the graph files (dns-graph.dot / .svg) instead of running
FMESH_GRAPH=1 go run .
```
