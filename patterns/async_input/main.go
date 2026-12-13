package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-examples/internal"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

func main() {
	fmt.Println("=== Async HTTP Crawler Demo ===")
	fmt.Println("This example demonstrates async signal processing: URLs are injected")
	fmt.Println("on a 3-second timer, crawled, and results flow through channels.")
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

	urls := []string{
		"http://fffff.com",
		"https://google.com",
		"http://habr.com",
		"http://localhost:80",
		"https://postman-echo.com/delay/1",
		"https://postman-echo.com/delay/3",
		"https://postman-echo.com/delay/5",
		"https://postman-echo.com/delay/10",
	}

	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	resultsChan := make(chan []any)
	doneChan := make(chan struct{})

	fmt.Println("Starting URL injection loop (1 URL every 3 seconds)...")

	go func() {
		for {
			<-ticker.C
			if len(urls) == 0 {
				close(resultsChan)
				return
			}
			url := urls[0]
			urls = urls[1:]

			if err := fm.Components().ByName("web crawler").InputByName("url").PutSignals(signal.New(url)); err != nil {
				fmt.Println("Failed to put url:", err)
				continue
			}
			_, err := fm.Run(context.Background())
			if err != nil {
				fmt.Println("fmesh returned error ", err)
			}

			if fm.Components().ByName("web crawler").OutputByName("headers").HasSignals() {
				// No need to clear the port: the next Run starts by clearing every output
				resultsChan <- slices.Collect(fm.Components().ByName("web crawler").OutputByName("headers").Signals().Payloads())
			}
		}
	}()

	go func() {
		for {
			results, ok := <-resultsChan
			if !ok {
				fmt.Println("[Consumer] Results channel closed. Shutting down.")
				doneChan <- struct{}{}
				return
			}

			for _, result := range results {
				for url, headers := range result.(map[string]http.Header) {
					fmt.Printf("[Consumer] %s: %d header(s), Content-Type %q\n", url, len(headers), headers.Get("Content-Type"))
				}
			}
		}
	}()

	<-doneChan
	fmt.Println("=== Async HTTP Crawler Demo Complete ===")
}

func getMesh() (*fmesh.FMesh, error) {
	// The mesh runs with no time limit, so the client's timeout is what stops a slow URL
	client := &http.Client{Timeout: 8 * time.Second}

	crawler, err := component.New("web crawler",
		component.WithDescription("gets http headers from given url"),
		component.WithInputs("url"),
		component.WithOutputs("errors", "headers"),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) error {
			for sig := range this.InputByName("url").Signals().All() {
				url, err := sig.As[string]()
				if err != nil {
					return err
				}
				request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
				if err != nil {
					if putErr := this.OutputByName("errors").PutSignals(signal.New(fmt.Errorf("got error: %w from url: %s", err, url))); putErr != nil {
						return putErr
					}
					continue
				}

				response, err := client.Do(request)
				if err != nil {
					if putErr := this.OutputByName("errors").PutSignals(signal.New(fmt.Errorf("got error: %w from url: %s", err, url))); putErr != nil {
						return putErr
					}
					continue
				}
				// Only the headers are needed, so the body is closed unread
				_ = response.Body.Close()

				if len(response.Header) == 0 {
					if putErr := this.OutputByName("errors").PutSignals(signal.New(fmt.Errorf("no headers for url %s", url))); putErr != nil {
						return putErr
					}
					continue
				}

				err = this.OutputByName("headers").PutSignals(signal.New(map[string]http.Header{
					url: response.Header,
				}))
				if err != nil {
					return err
				}
			}

			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("crawler component: %w", err)
	}

	logger, err := component.New("error logger",
		component.WithDescription("logs http errors"),
		component.WithInputs("error"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			for sig := range this.InputByName("error").Signals().All() {
				e, err := sig.As[error]()
				if err != nil {
					return err
				}
				fmt.Println("Error logger says:", e)
			}

			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("logger component: %w", err)
	}

	if err := crawler.OutputByName("errors").PipeTo(logger.InputByName("error")); err != nil {
		return nil, fmt.Errorf("pipe crawler→logger: %w", err)
	}

	fm, err := fmesh.New("web scraper",
		fmesh.WithErrorHandlingStrategy(fmesh.StopOnFirstErrorOrPanic),
		fmesh.WithUnlimitedTime(),
		fmesh.WithUnlimitedCycles(),
	)
	if err != nil {
		return nil, fmt.Errorf("new mesh: %w", err)
	}
	if err := fm.AddComponents(crawler, logger); err != nil {
		return nil, fmt.Errorf("add components: %w", err)
	}

	return fm, nil
}
