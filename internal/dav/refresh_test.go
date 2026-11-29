// SPDX-License-Identifier: AGPL-3.0-only
package dav

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestRefreshWorkerUsesChangedCadenceWithoutRefreshingOtherAccounts(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	worker := NewRefreshWorker()
	var interval atomic.Int64
	interval.Store(int64(time.Hour))
	refreshes := make(chan int64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.Run(ctx, func(context.Context) ([]RefreshJob, error) {
			return []RefreshJob{{ID: 1, Interval: time.Duration(interval.Load())}, {ID: 2, Interval: time.Hour}}, nil
		}, func(ctx context.Context, id int64) {
			select {
			case refreshes <- id:
			case <-ctx.Done():
			}
		})
	}()
	assertRefresh := func(want int64) {
		t.Helper()
		select {
		case got := <-refreshes:
			if got != want {
				t.Fatalf("refresh = %d, want %d", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("worker did not refresh")
		}
	}
	assertRefresh(1)
	assertRefresh(2)
	worker.Wake()
	assertRefresh(1)
	assertRefresh(2)
	interval.Store(int64(time.Millisecond))
	worker.Reconfigure()
	assertRefresh(1)
	assertRefresh(1)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop")
	}
}
