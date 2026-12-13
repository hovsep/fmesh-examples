//go:build js && wasm

// Browser build: exports validateEmail(input) to JavaScript. It returns a
// Promise, because a js.FuncOf callback must not block: the mesh runs in a
// goroutine, and its time limit needs the JS event loop to make progress.
package main

import (
	"context"
	"syscall/js"
)

func main() {
	js.Global().Set("validateEmail", js.FuncOf(func(_ js.Value, args []js.Value) any {
		input := ""
		if len(args) > 0 {
			input = args[0].String()
		}
		// The executor runs synchronously inside Promise.New, so it can be
		// released as soon as the Promise exists.
		executor := js.FuncOf(func(_ js.Value, p []js.Value) any {
			resolve, reject := p[0], p[1]
			go func() {
				rep, err := Validate(context.Background(), input)
				if err != nil {
					reject.Invoke(js.Global().Get("Error").New(err.Error()))
					return
				}
				resolve.Invoke(toJS(rep))
			}()
			return nil
		})
		defer executor.Release()
		return js.Global().Get("Promise").New(executor)
	}))
	select {} // keep the exported function alive
}

// toJS turns a report into a plain object for the page.
func toJS(rep Report) js.Value {
	results := make([]any, 0, len(rep.Verdict.Results))
	for _, r := range rep.Verdict.Results {
		results = append(results, map[string]any{
			"check":    r.Check,
			"severity": r.Severity.String(),
			"message":  r.Message,
		})
	}
	trace := make([]any, 0, len(rep.Trace))
	for _, names := range rep.Trace {
		cycle := make([]any, 0, len(names))
		for _, n := range names {
			cycle = append(cycle, n)
		}
		trace = append(trace, cycle)
	}
	return js.ValueOf(map[string]any{
		"status":  rep.Verdict.Status,
		"results": results,
		"trace":   trace,
	})
}
