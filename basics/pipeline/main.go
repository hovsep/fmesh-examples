package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-examples/internal"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

const (
	portIn             = "in"
	portOut            = "out"
	tokenizerDelimiter = " "
)

func main() {
	fmt.Println("=== Text Processing Pipeline ===")
	fmt.Println("Architecture: stdin → persist input → file reader → tokenizer")
	fmt.Println("             → stop-word filter → counter → persist results")
	fmt.Println()

	fm, err := getMesh()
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

	fmt.Println("Starting the pipeline: reading user input from stdin...")
	err = fm.Components().Find(func(c *component.Component) bool {
		return c.Meta().ValueIs("stage", "1")
	}).InputByName(portIn).PutSignals(signal.New("start"))
	if err != nil {
		fmt.Println("Failed to put the start signal:", err)
		os.Exit(1)
	}

	_, err = fm.Run(context.Background())
	if err != nil {
		fmt.Println("Pipeline finished with error:", err)
		os.Exit(1)
	}

	fmt.Println()
	fmt.Println("Pipeline finished successfully")

	resultFileName := fm.Components().Find(func(c *component.Component) bool {
		return c.Meta().ValueIs("stage", strconv.Itoa(fm.Components().Len()))
	}).OutputByName(portOut).Signals().FirstPayloadOrDefault("")

	if resultFileName == "" {
		fmt.Println("No results file was written")
		return
	}
	fmt.Println("Token counts written to", resultFileName)
}

func getMesh() (*fmesh.FMesh, error) {
	stdinReader, err := getStdInReader("read-stdin", "Please input text and press ENTER")
	if err != nil {
		return nil, fmt.Errorf("read-stdin component: %w", err)
	}
	persistInput, err := getFileWriter("persist-input")
	if err != nil {
		return nil, fmt.Errorf("persist-input component: %w", err)
	}

	fileReader, err := getFileReader("read-file")
	if err != nil {
		return nil, fmt.Errorf("read-file component: %w", err)
	}
	tokenizer, err := getTokenizer("tokenize", tokenizerDelimiter)
	if err != nil {
		return nil, fmt.Errorf("tokenize component: %w", err)
	}
	filter, err := getFilter("remove-stop-words", map[string]bool{"yes": true, "no": true})
	if err != nil {
		return nil, fmt.Errorf("remove-stop-words component: %w", err)
	}
	tokenCounter, err := getTokenCounter("counter-tokens")
	if err != nil {
		return nil, fmt.Errorf("counter-tokens component: %w", err)
	}
	persistResults, err := getFileWriter("persist-results")
	if err != nil {
		return nil, fmt.Errorf("persist-results component: %w", err)
	}
	return buildPipeline(
		"demo-pipeline",
		stdinReader,
		persistInput,
		fileReader,
		tokenizer,
		filter,
		tokenCounter,
		persistResults,
	)
}

func getFileReader(name string) (*component.Component, error) {
	return component.New(name,
		component.WithDescription("read file"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			fileName := this.InputByName(portIn).Signals().FirstPayloadOrDefault("")
			if fileName == "" {
				return errors.New("no input filename")
			}

			fmt.Println("  Stage 3 → read-file: reading input file...")
			root, err := os.OpenRoot(".")
			if err != nil {
				return err
			}
			defer root.Close()

			file, err := root.Open(fileName)
			if err != nil {
				return err
			}
			defer file.Close()

			contents, err := io.ReadAll(file)
			if err != nil {
				return err
			}

			return this.OutputByName(portOut).PutSignals(signal.New(string(contents)))
		}),
	)
}

func getFileWriter(name string) (*component.Component, error) {
	return component.New(name,
		component.WithDescription("write to file"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			root, err := os.OpenRoot(".")
			if err != nil {
				return err
			}
			defer root.Close()

			stageLabel := this.Meta().ValueOrDefault("stage", "")
			fileName := fmt.Sprintf("stage-%s_%s_%d", stageLabel, this.Name(), time.Now().UnixNano())
			file, err := root.Create(fileName)
			if err != nil {
				return err
			}
			defer file.Close()

			for s := range this.InputByName(portIn).Signals().All() {
				line, err := s.As[string]()
				if err != nil {
					return err
				}
				if _, err := file.WriteString(line + "\n"); err != nil {
					return err
				}
			}

			if err := file.Sync(); err != nil {
				return err
			}

			fmt.Printf("  Stage %s → %s: wrote data\n", stageLabel, this.Name())
			return this.OutputByName(portOut).PutSignals(signal.New(fileName))
		}),
	)
}

func getStdInReader(name, prompt string) (*component.Component, error) {
	return component.New(name,
		component.WithDescription("read a line from stdin"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			scanner := bufio.NewScanner(os.Stdin)
			fmt.Println(prompt)
			if !scanner.Scan() {
				return errors.New("failed to read from STDIN")
			}
			input := scanner.Text()
			if input != "" {
				return this.OutputByName(portOut).PutSignals(signal.New(input))
			}
			return nil
		}),
	)
}

func getTokenizer(name, delimiter string) (*component.Component, error) {
	return component.New(name,
		component.WithDescription("tokenize text"),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) error {
			text := this.InputByName(portIn).Signals().FirstPayloadOrDefault("")
			if text == "" {
				this.Logger().WarnContext(ctx, "got empty text, aborting activation")
				return nil
			}

			tokens := strings.Split(text, delimiter)
			tokenCount := 0
			for _, t := range tokens {
				t = strings.TrimSuffix(t, "\n")
				if t == "" {
					continue
				}
				tokenCount++
				if err := this.OutputByName(portOut).PutSignals(signal.New(t)); err != nil {
					return err
				}
			}
			fmt.Printf("  Stage 4 → tokenize: tokenization complete, %d token(s)\n", tokenCount)
			return nil
		}),
	)
}

func getFilter(name string, blockList map[string]bool) (*component.Component, error) {
	return component.New(name,
		component.WithDescription("filter-tokens"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			allSignals := this.InputByName(portIn).Signals()

			filtered := signal.NewGroup()
			for sig := range allSignals.All() {
				word, err := sig.As[string]()
				if err != nil {
					return err
				}
				if !blockList[word] {
					filtered = filtered.With(sig)
				}
			}
			return this.OutputByName(portOut).PutSignalGroups(filtered)
		}),
	)
}

func getTokenCounter(name string) (*component.Component, error) {
	return component.New(name,
		component.WithDescription("count tokens"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			counters := make(map[string]int)
			for sig := range this.InputByName(portIn).Signals().All() {
				token, err := sig.As[string]()
				if err != nil {
					return err
				}
				counters[token]++
			}
			for t, count := range counters {
				if err := this.OutputByName(portOut).PutSignals(signal.New(fmt.Sprintf("%s:%d", t, count))); err != nil {
					return err
				}
			}
			return nil
		}),
	)
}

func buildPipeline(name string, components ...*component.Component) (*fmesh.FMesh, error) {
	stageIndex := 1
	for _, c := range components {
		c.Meta().Set("stage", strconv.Itoa(stageIndex))
		if err := c.AddInputs(portIn); err != nil {
			return nil, fmt.Errorf("add input to %s: %w", c.Name(), err)
		}
		if err := c.AddOutputs(portOut); err != nil {
			return nil, fmt.Errorf("add output to %s: %w", c.Name(), err)
		}
		stageIndex++
	}

	fm, err := fmesh.New(name,
		fmesh.WithErrorHandlingStrategy(fmesh.StopOnFirstErrorOrPanic),
		fmesh.WithLogger(slog.New(slog.NewTextHandler(os.Stdout, nil))),
	)
	if err != nil {
		return nil, fmt.Errorf("new mesh: %w", err)
	}

	if err := fm.AddComponents(components...); err != nil {
		return nil, fmt.Errorf("add components: %w", err)
	}

	stageIndex = 1
	for _, c := range components {
		if stageIndex > 1 {
			prev := components[stageIndex-2]
			if err := prev.OutputByName(portOut).PipeTo(c.InputByName(portIn)); err != nil {
				return nil, fmt.Errorf("pipe stage %d→%d: %w", stageIndex-1, stageIndex, err)
			}
		}
		stageIndex++
	}

	return fm, nil
}
