package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-examples/internal"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

const (
	routerName     = "router"
	tellerName     = "teller"
	supervisorName = "supervisor"
	outboxName     = "outbox" // the edge of the system: messages to the outside world
	portExternal   = "external"
	portIn         = "in"
)

// Opening balances. A restarted account starts again from here.
var accounts = map[string]int{"alice": 100, "bob": 50, "carol": 20}

func main() {
	fmt.Println("=== Actor Model Demo ===")
	fmt.Println("Bank accounts, a teller and a supervisor; actors change their own state only, in response to messages.")
	fmt.Println()

	fm, err := newSystem()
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

	fmt.Println("Run 1: transfers, a freeze and a corrupted message")
	out, cycles, err := deliver(fm, scenario()...)
	if err != nil {
		fmt.Println("Run failed:", err)
		os.Exit(1)
	}
	printMessages(out)
	fmt.Printf("(%d cycles)\n\n", cycles)

	fmt.Println("Run 2: ask every account and the supervisor for a snapshot")
	out, cycles, err = deliver(fm, inspectAll()...)
	if err != nil {
		fmt.Println("Run failed:", err)
		os.Exit(1)
	}
	printMessages(out)
	fmt.Printf("(%d cycles)\n", cycles)
}

// scenario is what the outside world sends in the first run.
func scenario() []*signal.Signal {
	transfer := func(id, from, to string, amount int) *signal.Signal {
		return message(tellerName, "transfer", transferOrder{ID: id, From: from, To: to, Amount: amount})
	}
	return []*signal.Signal{
		transfer("t1", "alice", "bob", 30),
		transfer("t2", "bob", "alice", 500), // bob has 50
		message("carol", "freeze", nil),
		transfer("t3", "carol", "alice", 10), // carol is frozen by then
		message("bob", "deposit", "a lot"),   // a body the account does not expect: it panics
	}
}

func inspectAll() []*signal.Signal {
	var msgs []*signal.Signal
	for _, name := range append(slices.Sorted(maps.Keys(accounts)), supervisorName) {
		msgs = append(msgs, message(name, "inspect", nil).WithMeta(metaReplyTo, outboxName).WithMeta(metaCorr, "inspect "+name))
	}
	return msgs
}

// deliver hands messages from the outside world to the router, runs the
// system until it is quiet, and returns what reached the outbox. The driver
// never reads or writes an actor's state: it talks to the system through
// messages only.
func deliver(fm *fmesh.FMesh, msgs ...*signal.Signal) ([]*signal.Signal, int, error) {
	if err := fm.ComponentByName(routerName).InputByName(portIn).PutSignals(msgs...); err != nil {
		return nil, 0, err
	}
	ri, err := fm.Run(context.Background())
	if err != nil {
		return nil, 0, err
	}
	external := fm.ComponentByName(outboxName).OutputByName(portExternal)
	out := slices.Collect(external.Signals().All())
	if err := external.Clear(context.Background()); err != nil {
		return nil, 0, err
	}
	return out, ri.Cycles.Last().Number(), nil
}

func printMessages(msgs []*signal.Signal) {
	for _, m := range msgs {
		fmt.Printf("  %-10s %-16s %v\n", m.Meta().ValueOrDefault(metaFrom, ""), m.Meta().ValueOrDefault(metaType, ""), m.Payload())
	}
}

func newSystem() (*fmesh.FMesh, error) {
	// IgnoreAll: one actor's failure must not stop the system. The supervisor
	// deals with it.
	fm, err := fmesh.New("actor model",
		fmesh.WithDescription("Bank accounts, a teller and a supervisor as actors"),
		fmesh.WithErrorHandlingStrategy(fmesh.IgnoreAll),
	)
	if err != nil {
		return nil, err
	}

	var actors []*component.Component
	for _, name := range slices.Sorted(maps.Keys(accounts)) {
		a, err := newAccount(name, accounts[name])
		if err != nil {
			return nil, err
		}
		if err := a.SetupHooks(reportFailures); err != nil {
			return nil, err
		}
		actors = append(actors, a)
	}
	for _, build := range []func() (*component.Component, error){newTeller, newSupervisor, newOutbox} {
		a, err := build()
		if err != nil {
			return nil, err
		}
		actors = append(actors, a)
	}

	names := make([]string, 0, len(actors))
	for _, a := range actors {
		names = append(names, a.Name())
	}
	router, err := newRouter(names)
	if err != nil {
		return nil, err
	}
	for _, a := range actors {
		if err := a.OutputByName(portOut).PipeTo(router.InputByName(portIn)); err != nil {
			return nil, err
		}
		if err := router.OutputByName(a.Name()).PipeTo(a.InputByName(portMailbox)); err != nil {
			return nil, err
		}
	}
	if err := fm.AddComponents(append(actors, router)...); err != nil {
		return nil, err
	}
	return fm, nil
}

// newRouter forwards every message to the mailbox named in its "to". A
// message to an unknown address goes to the outbox as "undeliverable".
func newRouter(addresses []string) (*component.Component, error) {
	return component.New(routerName,
		component.WithDescription("Delivers every message to the mailbox named in its \"to\""),
		component.WithInputs(portIn),
		component.WithOutputs(addresses...),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			for msg := range this.InputByName(portIn).Signals().All() {
				to := msg.Meta().ValueOrDefault(metaTo, "")
				out := this.OutputByName(to)
				if out == nil {
					// Dead letter: tell the outside world, keep delivering the rest.
					out = this.OutputByName(outboxName)
					msg = message(outboxName, "undeliverable", fmt.Sprintf("%s to %q", msg.Meta().ValueOrDefault(metaType, ""), to)).
						WithMeta(metaFrom, routerName)
				}
				if err := out.PutSignals(msg); err != nil {
					return err
				}
			}
			return nil
		}),
	)
}

// newOutbox passes messages to the outside world: its output has no pipe, so
// they stay there until the driver takes them.
func newOutbox() (*component.Component, error) {
	return component.New(outboxName,
		component.WithDescription("The edge of the system"),
		component.WithInputs(portMailbox),
		component.WithOutputs(portOut, portExternal),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			return this.OutputByName(portExternal).PutSignalGroups(this.InputByName(portMailbox).Signals())
		}),
	)
}
