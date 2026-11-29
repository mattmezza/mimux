// SPDX-License-Identifier: AGPL-3.0-only
package dav

import (
	"context"
	"time"
)

type RefreshJob struct {
	ID         int64
	Interval   time.Duration
	LastSynced time.Time
}

type RefreshWorker struct {
	wake, settings chan struct{}
}

func NewRefreshWorker() RefreshWorker {
	return RefreshWorker{wake: make(chan struct{}, 1), settings: make(chan struct{}, 1)}
}

func (w RefreshWorker) Wake()        { signalRefreshWorker(w.wake) }
func (w RefreshWorker) Reconfigure() { signalRefreshWorker(w.settings) }

func signalRefreshWorker(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (w RefreshWorker) Run(ctx context.Context, schedule func(context.Context) ([]RefreshJob, error), sync func(context.Context, int64)) {
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	lastAttempt := map[int64]time.Time{}
	select {
	case <-w.wake:
	default:
	}
	force := true
	for ctx.Err() == nil {
		jobs, err := schedule(ctx)
		delay := time.Minute
		if err == nil {
			delay = time.Hour
			active := make(map[int64]time.Time, len(jobs))
			for _, job := range jobs {
				if ctx.Err() != nil {
					return
				}
				last := lastAttempt[job.ID]
				if job.LastSynced.After(last) {
					last = job.LastSynced
				}
				if force || last.IsZero() || time.Since(last) >= job.Interval {
					sync(ctx, job.ID)
					last = time.Now()
				}
				active[job.ID] = last
				delay = min(delay, time.Until(last.Add(job.Interval)))
			}
			lastAttempt = active
			force = false
		}
		timer.Reset(delay)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-w.wake:
			force = true
		case <-w.settings:
		}
		timer.Stop()
	}
}
