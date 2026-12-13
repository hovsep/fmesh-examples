//go:build !js || !wasm

// Host build: validates the addresses given as arguments and prints the
// verdicts. The browser build is main_js.go.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/hovsep/fmesh-examples/internal"
)

func main() {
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

	inputs := os.Args[1:]
	if len(inputs) == 0 {
		fmt.Println("usage: go run . <email> [<email>...]")
		os.Exit(2)
	}
	for _, in := range inputs {
		rep, err := Validate(context.Background(), in)
		if err != nil {
			fmt.Println("Run failed:", err)
			os.Exit(1)
		}
		fmt.Printf("%q: %s (%d busy cycles)\n", in, rep.Verdict.Status, len(rep.Trace))
		for _, r := range rep.Verdict.Results {
			fmt.Printf("  %-8s %-14s %s\n", r.Severity, r.Check, r.Message)
		}
		fmt.Println()
	}
}
