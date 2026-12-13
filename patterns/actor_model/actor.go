package main

import (
	"context"
	"fmt"

	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

// Every actor has one input and one output.
const (
	portMailbox = "mailbox"
	portOut     = "out"
)

// Message metadata. The payload is the body.
const (
	metaTo      = "to"       // address: the receiving actor's name
	metaFrom    = "from"     // the sender
	metaType    = "type"     // what the message asks for; picks the handler
	metaReplyTo = "reply_to" // ask: where the answer goes
	metaCorr    = "corr"     // ask: id that ties the answer to the question
)

// The one state key every actor has: the name of its handler table.
const stateBehaviour = "behaviour"

// message is a convenience for building a signal that is a message.
func message(to, typ string, body any) *signal.Signal {
	return signal.New(body).WithMeta(metaTo, to).WithMeta(metaType, typ)
}

// handler handles one message. It may change the actor's state and send
// messages with send; nothing else touches the state.
type handler func(a *actor, msg *signal.Signal) error

// actor is what a handler gets: the actor's own state and a way to send.
type actor struct {
	this *component.Component
}

func (a *actor) name() string           { return a.this.Name() }
func (a *actor) state() component.State { return a.this.State() }

// send puts a message on the actor's output; the router delivers it.
func (a *actor) send(msg *signal.Signal) error {
	return a.this.OutputByName(portOut).PutSignals(msg.WithMeta(metaFrom, a.name()))
}

// reply answers an ask: to its reply_to, with the same corr.
func (a *actor) reply(ask *signal.Signal, typ string, body any) error {
	return a.send(message(ask.Meta().ValueOrDefault(metaReplyTo, ""), typ, body).
		WithMeta(metaCorr, ask.Meta().ValueOrDefault(metaCorr, "")))
}

// become switches the handler table used for the next message.
func (a *actor) become(behaviour string) { a.state().Set(stateBehaviour, behaviour) }

// newActor builds an actor: a component whose activation handles the mailbox
// one message at a time, in arrival order, with the handler table its current
// behaviour names. The behaviours map is the whole actor definition.
func newActor(name, initial string, behaviours map[string]map[string]handler, init func(component.State)) (*component.Component, error) {
	return component.New(name,
		component.WithInputs(portMailbox),
		component.WithOutputs(portOut),
		component.WithInitialState(func(s component.State) {
			s.Set(stateBehaviour, initial)
			if init != nil {
				init(s)
			}
		}),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			a := &actor{this: this}
			for msg := range this.InputByName(portMailbox).Signals().All() {
				behaviour, err := a.state().GetTyped[string](stateBehaviour)
				if err != nil {
					return err
				}
				typ := msg.Meta().ValueOrDefault(metaType, "")
				h, ok := behaviours[behaviour][typ]
				if !ok {
					return fmt.Errorf("%s (%s) cannot handle %q", name, behaviour, typ)
				}
				if err := h(a, msg); err != nil {
					return err
				}
			}
			return nil
		}),
	)
}
