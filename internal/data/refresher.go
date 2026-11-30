package data

import (
	"context"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

// minRetryDelay is the first wait after a failed refresh.
const minRetryDelay = time.Minute

// Refresher periodically refreshes M3U and EPG data.
type Refresher struct {
	log      logrus.FieldLogger
	fetcher  *Fetcher
	interval time.Duration

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

// NewRefresher creates a new data refresher.
func NewRefresher(log logrus.FieldLogger, fetcher *Fetcher, interval time.Duration) *Refresher {
	return &Refresher{
		log:      log.WithField("component", "refresher"),
		fetcher:  fetcher,
		interval: interval,
	}
}

// Start begins the refresh loop. With retrySoon (the initial fetch failed),
// the first attempt runs after the shortest retry delay instead of a full
// interval.
func (r *Refresher) Start(ctx context.Context, retrySoon bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cancel != nil {
		return nil // Already running
	}

	refreshCtx, cancel := context.WithCancel(ctx)
	r.cancel = cancel
	r.done = make(chan struct{})

	first := r.interval
	if retrySoon {
		first = r.retryDelay(1)
	}

	go r.run(refreshCtx, first)

	r.log.WithFields(logrus.Fields{"interval": r.interval, "first": first}).Info("Data refresher started")

	return nil
}

// Stop stops the refresh loop.
func (r *Refresher) Stop() error {
	r.mu.Lock()
	cancel := r.cancel
	done := r.done
	r.cancel = nil
	r.done = nil
	r.mu.Unlock()

	if cancel != nil {
		cancel()

		if done != nil {
			<-done
		}
	}

	r.log.Info("Data refresher stopped")

	return nil
}

func (r *Refresher) run(ctx context.Context, first time.Duration) {
	defer close(r.done)

	timer := time.NewTimer(first)
	defer timer.Stop()

	failures := 0

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		if r.refresh(ctx) {
			failures = 0

			timer.Reset(r.interval)

			continue
		}

		failures++
		delay := r.retryDelay(failures)

		r.log.WithFields(logrus.Fields{"failures": failures, "retryIn": delay}).Warn("Refresh failed, keeping previous data")
		timer.Reset(delay)
	}
}

// retryDelay backs off from minRetryDelay, doubling per consecutive failure,
// capped at the refresh interval.
func (r *Refresher) retryDelay(failures int) time.Duration {
	delay := minRetryDelay

	for i := 1; i < failures && delay < r.interval; i++ {
		delay *= 2
	}

	return min(delay, r.interval)
}

func (r *Refresher) refresh(ctx context.Context) bool {
	r.log.Info("Refreshing data")

	if err := r.fetcher.FetchAll(ctx); err != nil {
		r.log.WithError(err).Error("Failed to refresh data")

		return false
	}

	r.log.Info("Data refreshed successfully")

	return true
}
