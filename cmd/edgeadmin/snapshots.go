package main

import (
	"context"
	"sync"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

type snapshotBatch struct {
	done     chan struct{}
	snapshot agentapi.Snapshot
	err      error
}

func batchSnapshots(collect func(context.Context) (agentapi.Snapshot, error)) func(context.Context) (agentapi.Snapshot, error) {
	var mu, collecting sync.Mutex
	var next *snapshotBatch
	run := func(batch *snapshotBatch) {
		collecting.Lock()
		defer collecting.Unlock()
		time.Sleep(time.Millisecond)
		mu.Lock()
		next = nil
		mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		batch.snapshot, batch.err = collect(ctx)
		close(batch.done)
	}
	return func(ctx context.Context) (agentapi.Snapshot, error) {
		if err := ctx.Err(); err != nil {
			return agentapi.Snapshot{}, err
		}
		mu.Lock()
		if next == nil {
			next = &snapshotBatch{done: make(chan struct{})}
			go run(next)
		}
		batch := next
		mu.Unlock()
		select {
		case <-ctx.Done():
			return agentapi.Snapshot{}, ctx.Err()
		case <-batch.done:
			if err := ctx.Err(); err != nil {
				return agentapi.Snapshot{}, err
			}
			return batch.snapshot, batch.err
		}
	}
}
