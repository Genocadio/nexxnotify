package main

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// job is work repeated on a timer in the background.
type job struct {
	name  string
	every time.Duration
	run   func(context.Context) error
}

// runJobs runs every job on its own ticker until ctx is cancelled, then waits
// for each to return.
func runJobs(ctx context.Context, logger *slog.Logger, jobs []job) {
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(j.every)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if err := j.run(ctx); err != nil && ctx.Err() == nil {
						logger.Error("background job failed", "job", j.name, "error", err)
					}
				}
			}
		}()
	}
	wg.Wait()
}
