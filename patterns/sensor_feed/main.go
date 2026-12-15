package main

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-examples/internal"
	"github.com/hovsep/fmesh-hub/plugins/feed"
	"github.com/hovsep/fmesh/component"
)

const (
	componentKeepalive = "keepalive"
	componentParse     = "parse"
	componentMonitor   = "monitor"

	portIn      = "in"
	portStop    = "stop"
	portOut     = "out"
	portRaw     = "raw"
	portReading = "reading"

	alertAbove = 30.0 // a reading above this many degrees raises an alert
)

// reading is one parsed sensor line
type reading struct {
	Room    string
	Degrees float64
}

// stats is what the monitor keeps per room in its State
type stats struct {
	Count int
	Sum   float64
	Max   float64
}

func main() {
	fmt.Println("=== Sensor Feed Demo ===")
	fmt.Println("Sensors send readings while the mesh runs; the feed plugin puts them on the mesh between cycles.")
	fmt.Println()

	ch := make(chan feed.Message, 16)
	fm, err := getMesh(ch)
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

	lines := []string{
		"kitchen=21.5", "garage=12.0", "kitchen=22.0", "server room=27.5",
		"garage=11.5", "server room=31.0", "kitchen=bad", "server room=33.5", "kitchen=23.0",
	}
	go sendReadings(ch, lines, 20*time.Millisecond)

	report, err := run(fm)
	if err != nil {
		fmt.Println("Run failed:", err)
		os.Exit(1)
	}
	fmt.Println()
	fmt.Println("Per room:")
	fmt.Print(report)
}

// sendReadings plays the sensors: one line per tick, then the stop message.
// It runs in its own goroutine while the mesh runs.
func sendReadings(ch chan<- feed.Message, lines []string, every time.Duration) {
	for _, line := range lines {
		time.Sleep(every)
		ch <- feed.PutPayloads(componentParse, portRaw, line)
	}
	ch <- feed.PutPayloads(componentKeepalive, portStop, true)
}

// run starts the mesh once and returns the per-room report once it stops
func run(fm *fmesh.FMesh) (string, error) {
	if _, err := fm.Run(context.Background()); err != nil {
		return "", err
	}

	all := fm.ComponentByName(componentMonitor).State().All()
	rooms := make([]string, 0, len(all))
	for room := range all {
		rooms = append(rooms, room)
	}
	sort.Strings(rooms)

	var b strings.Builder
	for _, room := range rooms {
		s, err := fm.ComponentByName(componentMonitor).State().GetTyped[stats](room)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "  %-12s %d reading(s), avg %.1f, max %.1f\n", room, s.Count, s.Sum/float64(s.Count), s.Max)
	}
	return b.String(), nil
}

func getMesh(ch chan feed.Message) (*fmesh.FMesh, error) {
	fm, err := fmesh.New("sensor feed",
		// Batch 0 takes every waiting message at each read; the timeout keeps
		// the keepalive loop from spinning while the sensors are quiet
		feed.WithChannel(ch, feed.WithBatch(0), feed.WithReadTimeout(5*time.Millisecond)),
		fmesh.WithUnlimitedCycles(),
		fmesh.WithTimeLimit(10*time.Second),
		fmesh.WithErrorHandlingStrategy(fmesh.StopOnFirstErrorOrPanic),
	)
	if err != nil {
		return nil, fmt.Errorf("new mesh: %w", err)
	}

	// The mesh stops naturally once no component activates, so something has
	// to stay busy while the sensors are quiet: keepalive loops a signal back
	// to itself until a stop message arrives through the feed
	keepalive, err := component.New(componentKeepalive,
		component.WithDescription("Keeps the mesh running until the feed says stop"),
		component.WithInputs(portIn, portStop),
		component.WithOutputs(portOut),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			if this.InputByName(portStop).HasSignals() {
				return nil // no loop signal: the mesh stops once the rest is done
			}
			return this.OutputByName(portOut).PutPayloads(true)
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("keepalive component: %w", err)
	}

	parse, err := component.New(componentParse,
		component.WithDescription("Parses room=degrees lines"),
		component.WithInputs(portRaw),
		component.WithOutputs(portReading),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			for sig := range this.InputByName(portRaw).Signals().All() {
				line, err := sig.As[string]()
				if err != nil {
					return err
				}
				room, value, ok := strings.Cut(line, "=")
				degrees, err := strconv.ParseFloat(value, 64)
				if !ok || err != nil {
					fmt.Printf("  skipped %q: not room=degrees\n", line)
					continue
				}
				if err := this.OutputByName(portReading).PutPayloads(reading{Room: room, Degrees: degrees}); err != nil {
					return err
				}
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("parse component: %w", err)
	}

	monitor, err := component.New(componentMonitor,
		component.WithDescription("Keeps per-room stats and alerts on high readings"),
		component.WithInputs(portReading),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			for sig := range this.InputByName(portReading).Signals().All() {
				r, err := sig.As[reading]()
				if err != nil {
					return err
				}
				fmt.Printf("  %-12s %5.1f\n", r.Room, r.Degrees)

				s := stats{Max: r.Degrees}
				if this.State().Has(r.Room) {
					if s, err = this.State().GetTyped[stats](r.Room); err != nil {
						return err
					}
				}
				s.Count++
				s.Sum += r.Degrees
				s.Max = max(s.Max, r.Degrees)
				this.State().Set(r.Room, s)

				if r.Degrees > alertAbove {
					fmt.Printf("  ALERT: %s is at %.1f\n", r.Room, r.Degrees)
				}
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("monitor component: %w", err)
	}

	if err := fm.AddComponents(keepalive, parse, monitor); err != nil {
		return nil, fmt.Errorf("add components: %w", err)
	}
	if err := keepalive.OutputByName(portOut).PipeTo(keepalive.InputByName(portIn)); err != nil {
		return nil, fmt.Errorf("keepalive loop: %w", err)
	}
	if err := parse.OutputByName(portReading).PipeTo(monitor.InputByName(portReading)); err != nil {
		return nil, fmt.Errorf("parse to monitor: %w", err)
	}
	// Seed the loop: without it the mesh would stop before the first reading
	if err := keepalive.InputByName(portIn).PutPayloads(true); err != nil {
		return nil, fmt.Errorf("seed keepalive: %w", err)
	}

	return fm, nil
}
