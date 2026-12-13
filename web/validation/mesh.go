package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

// Severity of one check's result, lowest first.
type Severity int

const (
	OK Severity = iota
	Info
	Warning
	Error
)

func (s Severity) String() string {
	return [...]string{"ok", "info", "warning", "error"}[s]
}

// Result is what one check reports. Problems are results, not activation
// errors: one failing rule does not stop the run, so every problem is shown.
type Result struct {
	Check    string
	Severity Severity
	Message  string
}

// Verdict is what the aggregate component builds from all results.
type Verdict struct {
	Status  string // "valid", "valid with warnings" or "invalid"
	Results []Result
}

// address is what parse sends to every check.
type address struct {
	Local  string
	Domain string
}

const (
	portIn      = "in"
	portOut     = "out"
	portResults = "results"
	portVerdict = "verdict"

	metaCheck = "check"
)

// check is one rule: a small function from a parsed address to a result.
type check struct {
	name string
	run  func(address) (Severity, string)
}

// checks run in parallel, in the same cycle, on the same parsed address.
// Adding a rule is one entry here: newMesh gives it a component and pipes.
var checks = []check{
	{"length", checkLength},
	{"local_syntax", checkLocalSyntax},
	{"domain_syntax", checkDomainSyntax},
	{"tld", checkTLD},
	{"disposable", checkDisposable},
	{"typo", checkTypo},
	{"role", checkRole},
	{"plus_tag", checkPlusTag},
}

func result(name string, sev Severity, msg string) *signal.Signal {
	return signal.New(Result{Check: name, Severity: sev, Message: msg}).WithMeta(metaCheck, name)
}

// newMesh builds normalize → parse → checks → aggregate. Parse sends to
// aggregate only on failure, and then the checks do not run: either way,
// every result reaches aggregate in the same cycle and it activates once.
func newMesh() (*fmesh.FMesh, error) {
	normalize, err := component.New("normalize",
		component.WithDescription("Trims spaces and lowercases the domain"),
		component.WithInputs(portIn),
		component.WithOutputs(portOut),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			for sig := range this.InputByName(portIn).Signals().All() {
				raw, err := sig.As[string]()
				if err != nil {
					return err
				}
				s := strings.TrimSpace(raw)
				if at := strings.LastIndex(s, "@"); at >= 0 {
					s = s[:at] + strings.ToLower(s[at:])
				}
				if err := this.OutputByName(portOut).PutSignals(signal.New(s)); err != nil {
					return err
				}
			}
			return nil
		}),
	)
	if err != nil {
		return nil, err
	}

	parse, err := component.New("parse",
		component.WithDescription("Splits the address into local part and domain"),
		component.WithInputs(portIn),
		component.WithOutputs(portOut, portResults),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			for sig := range this.InputByName(portIn).Signals().All() {
				s, err := sig.As[string]()
				if err != nil {
					return err
				}
				at := strings.LastIndex(s, "@")
				switch {
				case s == "":
					err = this.OutputByName(portResults).PutSignals(result("parse", Error, "empty address"))
				case at < 0:
					err = this.OutputByName(portResults).PutSignals(result("parse", Error, `no "@"`))
				case at == 0:
					err = this.OutputByName(portResults).PutSignals(result("parse", Error, `nothing before "@"`))
				case at == len(s)-1:
					err = this.OutputByName(portResults).PutSignals(result("parse", Error, `nothing after "@"`))
				default:
					err = this.OutputByName(portOut).PutSignals(signal.New(address{Local: s[:at], Domain: s[at+1:]}))
				}
				if err != nil {
					return err
				}
			}
			return nil
		}),
	)
	if err != nil {
		return nil, err
	}

	aggregate, err := component.New("aggregate",
		component.WithDescription("Collects every result into one verdict"),
		component.WithInputs(portResults),
		component.WithOutputs(portVerdict),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			var v Verdict
			for sig := range this.InputByName(portResults).Signals().All() {
				r, err := sig.As[Result]()
				if err != nil {
					return err
				}
				v.Results = append(v.Results, r)
			}
			slices.SortFunc(v.Results, func(a, b Result) int {
				return cmp.Or(cmp.Compare(b.Severity, a.Severity), cmp.Compare(a.Check, b.Check))
			})
			worst := OK
			for _, r := range v.Results {
				worst = max(worst, r.Severity)
			}
			switch worst {
			case Error:
				v.Status = "invalid"
			case Warning:
				v.Status = "valid with warnings"
			default:
				v.Status = "valid"
			}
			return this.OutputByName(portVerdict).PutSignals(signal.New(v))
		}),
	)
	if err != nil {
		return nil, err
	}

	if err := normalize.OutputByName(portOut).PipeTo(parse.InputByName(portIn)); err != nil {
		return nil, err
	}
	if err := parse.OutputByName(portResults).PipeTo(aggregate.InputByName(portResults)); err != nil {
		return nil, err
	}
	all := []*component.Component{normalize, parse, aggregate}
	for _, c := range checks {
		comp, err := newCheck(c)
		if err != nil {
			return nil, err
		}
		if err := parse.OutputByName(portOut).PipeTo(comp.InputByName(portIn)); err != nil {
			return nil, err
		}
		if err := comp.OutputByName(portOut).PipeTo(aggregate.InputByName(portResults)); err != nil {
			return nil, err
		}
		all = append(all, comp)
	}

	fm, err := fmesh.New("email validation",
		fmesh.WithDescription("Multistage email address validation"),
	)
	if err != nil {
		return nil, err
	}
	if err := fm.AddComponents(all...); err != nil {
		return nil, err
	}
	return fm, nil
}

func newCheck(c check) (*component.Component, error) {
	return component.New(c.name,
		component.WithDescription("Check: "+c.name),
		component.WithInputs(portIn),
		component.WithOutputs(portOut),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			for sig := range this.InputByName(portIn).Signals().All() {
				addr, err := sig.As[address]()
				if err != nil {
					return err
				}
				sev, msg := c.run(addr)
				if err := this.OutputByName(portOut).PutSignals(result(c.name, sev, msg)); err != nil {
					return err
				}
			}
			return nil
		}),
	)
}

// Report is one validation: the verdict plus which components activated in
// which cycle, so the page can show the mesh at work.
type Report struct {
	Verdict Verdict
	Trace   [][]string // components activated per cycle, by name; idle cycles left out
}

// Validate builds a fresh mesh, runs it on one input and reads the verdict.
// A fresh mesh per call is the simplest way to start with no leftover signals.
func Validate(ctx context.Context, input string) (Report, error) {
	fm, err := newMesh()
	if err != nil {
		return Report{}, err
	}
	if err := fm.ComponentByName("normalize").InputByName(portIn).PutSignals(signal.New(input)); err != nil {
		return Report{}, err
	}
	ri, err := fm.Run(ctx)
	if err != nil {
		return Report{}, err
	}
	out := fm.ComponentByName("aggregate").OutputByName(portVerdict).Signals()
	if out.Len() != 1 {
		return Report{}, fmt.Errorf("expected one verdict, got %d", out.Len())
	}
	v, err := out.First().As[Verdict]()
	if err != nil {
		return Report{}, err
	}
	rep := Report{Verdict: v}
	for c := range ri.Cycles.All() {
		var names []string
		for ar := range c.ActivationResults().All() {
			if ar.Activated() {
				names = append(names, ar.ComponentName())
			}
		}
		if len(names) == 0 {
			continue
		}
		slices.Sort(names)
		rep.Trace = append(rep.Trace, names)
	}
	return rep, nil
}
