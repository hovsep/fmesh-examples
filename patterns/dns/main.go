package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-examples/internal"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

const (
	resolverName = "resolver"

	portAsk      = "ask"      // client input: names the driver wants resolved
	portQuery    = "query"    // client -> resolver, resolver -> server
	portAnswer   = "answer"   // resolver -> client
	portResponse = "response" // server -> resolver

	metaID     = "id"
	metaName   = "name"
	metaClient = "client" // query from a client: who asked
	metaKind   = "kind"
	metaTTL    = "ttl"
	metaNow    = "now" // simulated clock, seconds

	stateAnswers = "answers" // client: name -> printable result
	stateCache   = "cache"   // resolver: name -> cached
	statePending = "pending" // resolver: lookup id -> lookup
	stateNextID  = "next id"
)

var clients = []string{"alice", "bob"}

func main() {
	fmt.Println("=== DNS Demo ===")
	fmt.Println("Two clients ask a recursive resolver; it walks root -> TLD -> authoritative and caches the answers.")
	fmt.Println()

	fm, err := newMesh()
	if err != nil {
		fmt.Println("Failed to build mesh:", err)
		os.Exit(1)
	}
	handled, err := internal.HandleGraphFlag(fm)
	if err != nil {
		fmt.Println("Failed to generate graph:", err)
		os.Exit(1)
	}
	if handled {
		return
	}

	queries := map[string][]string{
		"alice": {"www.example.com", "nope.example.com"},
		"bob":   {"example.com", "example.org"},
	}
	for _, now := range []int{0, 10, 100} {
		res, err := resolve(fm, now, queries)
		if err != nil {
			fmt.Println("Run failed:", err)
			os.Exit(1)
		}
		fmt.Printf("t=%3ds  %d cycles\n", now, res.cycles)
		for _, client := range clients {
			for _, name := range queries[client] {
				fmt.Printf("  %-5s %-18s %s\n", client, name, res.answers[client][name])
			}
		}
		fmt.Println()
	}
}

type result struct {
	answers map[string]map[string]string // client -> name -> answer
	cycles  int
}

// resolve runs the mesh once: every client asks its names at simulated time
// now, and the run ends when every answer is in.
func resolve(fm *fmesh.FMesh, now int, queries map[string][]string) (*result, error) {
	for _, client := range clients {
		c := fm.ComponentByName(client)
		c.State().Set(stateAnswers, map[string]string{})
		for _, name := range queries[client] {
			if err := c.InputByName(portAsk).PutSignals(signal.New(name).WithMeta(metaNow, now)); err != nil {
				return nil, err
			}
		}
	}
	ri, err := fm.Run(context.Background())
	if err != nil {
		return nil, err
	}
	res := &result{answers: map[string]map[string]string{}, cycles: ri.Cycles.Last().Number()}
	for _, client := range clients {
		answers, err := fm.ComponentByName(client).State().GetTyped[map[string]string](stateAnswers)
		if err != nil {
			return nil, err
		}
		res.answers[client] = answers
	}
	return res, nil
}

func newMesh() (*fmesh.FMesh, error) {
	fm, err := fmesh.New("dns", fmesh.WithDescription("Recursive resolver with a cache, root, TLD and authoritative servers"))
	if err != nil {
		return nil, err
	}

	resolver, err := newResolver()
	if err != nil {
		return nil, err
	}
	all := []*component.Component{resolver}

	for _, name := range clients {
		c, err := newClient(name)
		if err != nil {
			return nil, err
		}
		if err := c.OutputByName(portQuery).PipeTo(resolver.InputByName(portQuery)); err != nil {
			return nil, err
		}
		if err := resolver.OutputByName(toPort(name)).PipeTo(c.InputByName(portAnswer)); err != nil {
			return nil, err
		}
		all = append(all, c)
	}
	for _, s := range servers {
		c, err := newServer(s)
		if err != nil {
			return nil, err
		}
		if err := resolver.OutputByName(toPort(s.name)).PipeTo(c.InputByName(portQuery)); err != nil {
			return nil, err
		}
		if err := c.OutputByName(portResponse).PipeTo(resolver.InputByName(portResponse)); err != nil {
			return nil, err
		}
		all = append(all, c)
	}
	if err := fm.AddComponents(all...); err != nil {
		return nil, err
	}
	return fm, nil
}

// toPort is the resolver output that leads to a client or a server.
func toPort(name string) string { return "to_" + name }

func newClient(name string) (*component.Component, error) {
	return component.New(name,
		component.WithDescription("DNS client: sends its questions, keeps the answers"),
		component.WithInputs(portAsk, portAnswer),
		component.WithOutputs(portQuery),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			for s := range this.InputByName(portAsk).Signals().All() {
				name, err := s.As[string]()
				if err != nil {
					return err
				}
				q := signal.New(nil).
					WithMeta(metaName, name).
					WithMeta(metaClient, this.Name()).
					WithMeta(metaNow, s.Meta().ValueOrDefault(metaNow, 0))
				if err := this.OutputByName(portQuery).PutSignals(q); err != nil {
					return err
				}
			}
			answers, err := this.State().GetTyped[map[string]string](stateAnswers)
			if err != nil {
				return err
			}
			for s := range this.InputByName(portAnswer).Signals().All() {
				name := s.Meta().ValueOrDefault(metaName, "")
				if answers[name], err = s.As[string](); err != nil {
					return err
				}
			}
			return nil
		}),
	)
}

func newServer(s server) (*component.Component, error) {
	return component.New(s.name,
		component.WithDescription("Name server "+s.name),
		component.WithInputs(portQuery),
		component.WithOutputs(portResponse),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			for q := range this.InputByName(portQuery).Signals().All() {
				kind, value, ttl := s.answer(q.Meta().ValueOrDefault(metaName, ""))
				reply := signal.New(value).
					WithMeta(metaID, q.Meta().ValueOrDefault(metaID, "")).
					WithMeta(metaKind, kind).
					WithMeta(metaTTL, ttl)
				if err := this.OutputByName(portResponse).PutSignals(reply); err != nil {
					return err
				}
			}
			return nil
		}),
	)
}

// cached is one cache entry.
type cached struct {
	kind    string
	value   string
	expires int
}

// lookup is one question the resolver is working on.
type lookup struct {
	client string // who asked
	name   string // what they asked
	now    int
	target string   // the name being resolved now: name, or where its CNAME chain leads
	chain  []string // CNAME hops seen so far
}

func newResolver() (*component.Component, error) {
	outputs := make([]string, 0, len(clients)+len(servers))
	for _, c := range clients {
		outputs = append(outputs, toPort(c))
	}
	for _, s := range servers {
		outputs = append(outputs, toPort(s.name))
	}
	return component.New(resolverName,
		component.WithDescription("Recursive resolver: answers from its cache or walks the servers"),
		component.WithInputs(portQuery, portResponse),
		component.WithOutputs(outputs...),
		component.WithInitialState(func(s component.State) {
			s.Set(stateCache, map[string]cached{})
			s.Set(statePending, map[string]*lookup{})
			s.Set(stateNextID, 0)
		}),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			cache, err := this.State().GetTyped[map[string]cached](stateCache)
			if err != nil {
				return err
			}
			pending, err := this.State().GetTyped[map[string]*lookup](statePending)
			if err != nil {
				return err
			}
			r := &resolverRun{this: this, cache: cache, pending: pending}
			for q := range this.InputByName(portQuery).Signals().All() {
				l := &lookup{
					client: q.Meta().ValueOrDefault(metaClient, ""),
					name:   q.Meta().ValueOrDefault(metaName, ""),
					now:    q.Meta().ValueOrDefault(metaNow, 0),
				}
				l.target = l.name
				if err := r.step(l); err != nil {
					return err
				}
			}
			for resp := range this.InputByName(portResponse).Signals().All() {
				if err := r.response(resp); err != nil {
					return err
				}
			}
			return nil
		}),
	)
}

type resolverRun struct {
	this    *component.Component
	cache   map[string]cached
	pending map[string]*lookup
}

// step moves a lookup on: from the cache when it can, else from the root.
func (r *resolverRun) step(l *lookup) error {
	for {
		c, ok := r.cache[l.target]
		if !ok || c.expires <= l.now {
			return r.ask(l, rootServer)
		}
		switch c.kind {
		case kindCNAME:
			if err := l.follow(c.value); err != nil {
				return r.reply(l, "SERVFAIL ("+err.Error()+")")
			}
		case kindA:
			return r.reply(l, l.describe(c.value))
		default:
			return r.reply(l, kindNXDomain)
		}
	}
}

var errCNAMELoop = errors.New("CNAME loop")

func (l *lookup) follow(target string) error {
	if slices.Contains(l.chain, target) || target == l.name {
		return errCNAMELoop
	}
	l.chain = append(l.chain, target)
	l.target = target
	return nil
}

func (l *lookup) describe(address string) string {
	if len(l.chain) == 0 {
		return address
	}
	return address + " (via CNAME " + strings.Join(l.chain, " -> ") + ")"
}

// ask sends the lookup's current name to a server, one hop.
func (r *resolverRun) ask(l *lookup, server string) error {
	id, err := r.newID()
	if err != nil {
		return err
	}
	r.pending[id] = l
	q := signal.New(nil).WithMeta(metaID, id).WithMeta(metaName, l.target)
	return r.this.OutputByName(toPort(server)).PutSignals(q)
}

func (r *resolverRun) newID() (string, error) {
	n, err := r.this.State().GetTyped[int](stateNextID)
	if err != nil {
		return "", err
	}
	n++
	r.this.State().Set(stateNextID, n)
	return fmt.Sprintf("q%d", n), nil
}

func (r *resolverRun) response(resp *signal.Signal) error {
	id := resp.Meta().ValueOrDefault(metaID, "")
	l, ok := r.pending[id]
	if !ok {
		return fmt.Errorf("response to unknown query %q", id)
	}
	delete(r.pending, id)

	kind := resp.Meta().ValueOrDefault(metaKind, "")
	value, err := resp.As[string]()
	if err != nil {
		return err
	}
	if kind == kindReferral {
		return r.ask(l, value)
	}
	r.cache[l.target] = cached{kind: kind, value: value, expires: l.now + resp.Meta().ValueOrDefault(metaTTL, 0)}
	return r.step(l)
}

func (r *resolverRun) reply(l *lookup, answer string) error {
	a := signal.New(answer).WithMeta(metaName, l.name)
	return r.this.OutputByName(toPort(l.client)).PutSignals(a)
}
