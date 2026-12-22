package main

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

type waitingContext struct {
	context.Context
	waiting chan struct{}
}

func (c waitingContext) Done() <-chan struct{} {
	c.waiting <- struct{}{}
	return c.Context.Done()
}

func TestSnapshotReadStartsAfterAllItsWaitersJoin(t *testing.T) {
	for _, size := range []int{1, 4, 32, 128} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			var calls atomic.Int32
			started, finish := make(chan struct{}), make(chan struct{})
			firstErr := errors.New("radio unavailable")
			lookup := batchSnapshots(func(ctx context.Context) (agentapi.Snapshot, error) {
				n := calls.Add(1)
				if n == 1 {
					close(started)
					<-finish
					return agentapi.Snapshot{}, firstErr
				}
				return agentapi.Snapshot{ValidUntil: time.Unix(int64(n), 0)}, ctx.Err()
			})
			first := make(chan error, 1)
			go func() { _, err := lookup(context.Background()); first <- err }()
			<-started
			waiting := make(chan struct{}, size+1)
			ctx, cancel := context.WithCancel(context.Background())
			canceled := make(chan error, 1)
			go func() { _, err := lookup(waitingContext{ctx, waiting}); canceled <- err }()
			<-waiting
			cancel()
			if !errors.Is(<-canceled, context.Canceled) {
				t.Fatal("canceled request waited for the radio")
			}
			results := make(chan bool, size)
			for range size {
				go func() {
					s, err := lookup(waitingContext{context.Background(), waiting})
					results <- err == nil && s.ValidUntil.Unix() == 2
				}()
			}
			for range size {
				<-waiting
			}
			close(finish)
			if <-first != firstErr {
				t.Fatal("missing read failure")
			}
			for range size {
				if !<-results {
					t.Fatal("stale, canceled or duplicated read")
				}
			}
			s, err := lookup(context.Background())
			if err != nil || s.ValidUntil.Unix() != 3 {
				t.Fatal("completed snapshot reused")
			}
			if _, err = lookup(ctx); err != context.Canceled || calls.Load() != 3 {
				t.Fatal("canceled request triggered another read")
			}
		})
	}
}
