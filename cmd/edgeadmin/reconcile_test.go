package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

func TestUsageReadBudgetAndCursorSurviveBursts(t *testing.T) {
	b, err := openService(filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	b.switchesRead = time.Now()
	last := "start"
	for i, delay := range []time.Duration{0, 4 * time.Second, 9 * time.Second, 12 * time.Second, 6 * time.Second, 15 * time.Second, 0} {
		next := fmt.Sprint("page", i)
		b.reconcileFrom(func(ctx context.Context, key, cursor string) (*http.Response, error) {
			if cursor != last {
				t.Fatalf("read %q instead of %q", cursor, last)
			}
			deadline, set := ctx.Deadline()
			if !set || time.Until(deadline) > 10*time.Second {
				t.Fatal("missing bound on usage read")
			}
			if time.Until(deadline) < delay {
				return nil, context.DeadlineExceeded
			}
			body := fmt.Sprintf(`{"rows":[],"next_cursor":%q}`, next)
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		if ok := delay < 10*time.Second; ok != b.gatewayOK {
			t.Fatalf("usage latency %s, gateway available %t", delay, b.gatewayOK)
		} else if ok {
			last = next
		}
		var committed string
		if err = b.db.QueryRow("SELECT cursor FROM checkpoint").Scan(&committed); err != nil || committed != last {
			t.Fatal(err, committed, last)
		}
	}
}

func TestSharedKeySupportsEntireDevicePool(t *testing.T) {
	for devices := 1; devices <= 32; devices++ {
		for calls := 1; calls <= 4; calls++ {
			required := devices * calls
			if calls > agentapi.MaxConcurrentPerDevice || required > agentapi.MaxConcurrent || required > gatewayKeyCapacity {
				t.Fatalf("cannot serve %d devices with %d requests each", devices, calls)
			}
		}
	}
	if agentapi.MaxConcurrent != 128 || agentapi.MaxConcurrentPerDevice != 4 || gatewayKeyCapacity != agentapi.MaxConcurrent {
		t.Fatal("inconsistent ingress and gateway limits")
	}
}
