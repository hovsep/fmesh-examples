package main

import (
	"context"
	"fmt"

	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

// transferOrder is the body of a "transfer" message to the teller.
type transferOrder struct {
	ID     string
	From   string
	To     string
	Amount int
}

func (t transferOrder) String() string {
	return fmt.Sprintf("%s: %d from %s to %s", t.ID, t.Amount, t.From, t.To)
}

// State keys of an account.
const (
	stateBalance = "balance"
	stateOpening = "opening"
)

// newAccount is an actor that holds a balance. Its two behaviours are the
// two handler tables: "open" accepts withdrawals, "frozen" refuses them.
func newAccount(name string, opening int) (*component.Component, error) {
	balance := func(a *actor) (int, error) { return a.state().GetTyped[int](stateBalance) }
	deposit := func(a *actor, msg *signal.Signal) error {
		// A body that is not an int fails the activation: the demo's
		// "corrupted message" crashes the actor.
		amount, err := msg.As[int]()
		if err != nil {
			return fmt.Errorf("deposit: %w", err)
		}
		b, err := balance(a)
		if err != nil {
			return err
		}
		a.state().Set(stateBalance, b+amount)
		return nil
	}
	inspect := func(a *actor, msg *signal.Signal) error {
		b, err := balance(a)
		if err != nil {
			return err
		}
		return a.reply(msg, "snapshot", fmt.Sprintf("balance %d, %s", b, a.state().Get(stateBehaviour)))
	}
	restart := func(a *actor, _ *signal.Signal) error {
		a.state().Set(stateBalance, a.state().Get(stateOpening))
		a.become("open")
		return nil
	}

	return newActor(name, "open", map[string]map[string]handler{
		"open": {
			"deposit": deposit,
			"withdraw": func(a *actor, msg *signal.Signal) error {
				amount, err := msg.As[int]()
				if err != nil {
					return fmt.Errorf("withdraw: %w", err)
				}
				b, err := balance(a)
				if err != nil {
					return err
				}
				if amount > b {
					return a.reply(msg, "insufficient", b)
				}
				a.state().Set(stateBalance, b-amount)
				return a.reply(msg, "ok", amount)
			},
			"freeze":  func(a *actor, _ *signal.Signal) error { a.become("frozen"); return nil },
			"inspect": inspect,
			"restart": restart,
		},
		"frozen": {
			"deposit":  deposit,
			"withdraw": func(a *actor, msg *signal.Signal) error { return a.reply(msg, "frozen", nil) },
			"unfreeze": func(a *actor, _ *signal.Signal) error { a.become("open"); return nil },
			"inspect":  inspect,
			"restart":  restart,
		},
	}, func(s component.State) {
		s.Set(stateBalance, opening)
		s.Set(stateOpening, opening)
	})
}

// State key of the teller: transfers waiting for the withdrawal's answer, by id.
const statePending = "pending"

// newTeller runs transfers as a conversation: ask the payer to withdraw, and
// only when it answers "ok" tell the payee to deposit. Every transfer ends
// with a report to the outbox.
func newTeller() (*component.Component, error) {
	pending := func(a *actor) (map[string]transferOrder, error) {
		return a.state().GetTyped[map[string]transferOrder](statePending)
	}
	settle := func(answer string, done func(a *actor, t transferOrder) error) handler {
		return func(a *actor, msg *signal.Signal) error {
			open, err := pending(a)
			if err != nil {
				return err
			}
			id := msg.Meta().ValueOrDefault(metaCorr, "")
			t, ok := open[id]
			if !ok {
				return fmt.Errorf("answer %q to unknown transfer %q", answer, id)
			}
			delete(open, id)
			return done(a, t)
		}
	}
	failed := func(reason string) func(a *actor, t transferOrder) error {
		return func(a *actor, t transferOrder) error {
			return a.send(message(outboxName, "transfer failed", t.String()+": "+reason))
		}
	}

	return newActor(tellerName, "serving", map[string]map[string]handler{
		"serving": {
			"transfer": func(a *actor, msg *signal.Signal) error {
				t, err := msg.As[transferOrder]()
				if err != nil {
					return fmt.Errorf("transfer: %w", err)
				}
				open, err := pending(a)
				if err != nil {
					return err
				}
				open[t.ID] = t
				return a.send(message(t.From, "withdraw", t.Amount).WithMeta(metaReplyTo, tellerName).WithMeta(metaCorr, t.ID))
			},
			"ok": settle("ok", func(a *actor, t transferOrder) error {
				if err := a.send(message(t.To, "deposit", t.Amount)); err != nil {
					return err
				}
				return a.send(message(outboxName, "transfer done", t.String()))
			}),
			"insufficient": settle("insufficient", failed("insufficient funds")),
			"frozen":       settle("frozen", failed("account frozen")),
		},
	}, func(s component.State) {
		s.Set(statePending, map[string]transferOrder{})
	})
}

// State key of the supervisor: restarts so far, by actor.
const stateRestarts = "restarts"

// newSupervisor restarts actors that report a failure. Restart means: the
// actor goes back to its opening state; the message that crashed it is lost.
func newSupervisor() (*component.Component, error) {
	restarts := func(a *actor) (map[string]int, error) { return a.state().GetTyped[map[string]int](stateRestarts) }
	return newActor(supervisorName, "watching", map[string]map[string]handler{
		"watching": {
			"failed": func(a *actor, msg *signal.Signal) error {
				counts, err := restarts(a)
				if err != nil {
					return err
				}
				who := msg.Meta().ValueOrDefault(metaFrom, "")
				counts[who]++
				if err := a.send(message(outboxName, "restarting", fmt.Sprintf("%s: %v", who, msg.Payload()))); err != nil {
					return err
				}
				return a.send(message(who, "restart", nil))
			},
			"inspect": func(a *actor, msg *signal.Signal) error {
				counts, err := restarts(a)
				if err != nil {
					return err
				}
				return a.reply(msg, "snapshot", fmt.Sprintf("restarts %v", counts))
			},
		},
	}, func(s component.State) {
		s.Set(stateRestarts, map[string]int{})
	})
}

// reportFailures makes a failed actor tell the supervisor instead of stopping
// the system. Whatever the actor sent before failing is dropped: a crash
// loses the whole batch of messages it was handling.
func reportFailures(h *component.Hooks) {
	h.AfterActivation(func(ctx context.Context, ac *component.ActivationContext) error {
		if !ac.Result.IsError() && !ac.Result.IsPanic() {
			return nil
		}
		out := ac.Component.OutputByName(portOut)
		if err := out.Clear(ctx); err != nil {
			return err
		}
		return out.PutSignals(message(supervisorName, "failed", ac.Result.Err().Error()).WithMeta(metaFrom, ac.Component.Name()))
	})
}
