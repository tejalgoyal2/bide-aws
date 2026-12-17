// Package ingest polls BC Transit's feeds and records every new snapshot.
//
// EventBridge Scheduler fires at most once a minute, and the vehicle feed
// changes about every 15 seconds. So one invocation polls vehicles six times,
// ten seconds apart, and trip updates once (bide's own cadence). The other
// way to get a 10-second cadence is a server that is idle 99% of the time.
package ingest

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/tejalgoyal2/bide-aws/internal/feed"
	"github.com/tejalgoyal2/bide-aws/internal/metrics"
	"github.com/tejalgoyal2/bide-aws/internal/store"
)

// Sink stores one gzipped snapshot.
type Sink interface {
	PutSnapshot(ctx context.Context, f store.Feed, ts int64, z []byte) error
}

// Fetcher downloads one feed.
type Fetcher interface {
	Get(ctx context.Context, url string) ([]byte, error)
}

// Poller records snapshots. Last holds the newest feed timestamp written per
// feed: it survives between invocations while Lambda keeps the container warm,
// so an unchanged feed isn't written again. After a cold start a repeat write
// just overwrites the same item.
type Poller struct {
	Feeds   Fetcher
	Sink    Sink
	Metrics *metrics.Emitter
	Now     func() time.Time
	Sleep   func(context.Context, time.Duration) error
	Last    map[store.Feed]int64
}

// Result counts what one run did.
type Result struct {
	Polls, Written, Errors int
}

// Run polls vehicles `polls` times, `every` apart, and trip updates once at
// the start. It fails only if every poll failed, so one bad response doesn't
// count as a failed run, but a dead feed or a dead table does.
func (p *Poller) Run(ctx context.Context, polls int, every time.Duration) (Result, error) {
	if p.Last == nil {
		p.Last = map[store.Feed]int64{}
	}
	var res Result
	var lastErr error
	start := p.Now()
	for i := 0; i < polls; i++ {
		if i > 0 {
			wait := start.Add(time.Duration(i) * every).Sub(p.Now())
			if err := p.Sleep(ctx, wait); err != nil {
				break // out of time: the next invocation carries on
			}
		}
		feeds := []store.Feed{store.Vehicles}
		if i == 0 {
			feeds = append(feeds, store.Trips)
		}
		for _, f := range feeds {
			res.Polls++
			wrote, err := p.poll(ctx, f)
			if err != nil {
				res.Errors++
				lastErr = err
				p.Metrics.Emit(map[string]any{"feed": string(f), "error": err.Error()}, metrics.Metric{Name: "PollErrors", Unit: "Count", Value: 1})
				continue
			}
			if wrote {
				res.Written++
			}
		}
	}
	if res.Polls > 0 && res.Errors == res.Polls {
		return res, fmt.Errorf("every poll failed, last: %w", lastErr)
	}
	return res, nil
}

func (p *Poller) poll(ctx context.Context, f store.Feed) (bool, error) {
	url := feed.VehiclesURL
	if f == store.Trips {
		url = feed.TripsURL
	}
	raw, err := p.Feeds.Get(ctx, url)
	if err != nil {
		return false, err
	}
	var ts int64
	var body []byte
	var count int
	switch f {
	case store.Vehicles:
		var vs []feed.Vehicle
		ts, vs, err = feed.DecodeVehicles(raw)
		body, count = raw, len(vs)
	case store.Trips:
		var trips []feed.Trip
		ts, trips, err = feed.DecodeTrips(raw)
		if err == nil {
			body, err = feed.CompactTrips(trips)
		}
		count = len(trips)
	}
	if err != nil {
		return false, err
	}
	if ts == 0 {
		return false, errors.New("feed has no header timestamp")
	}
	age := p.Now().Sub(time.Unix(ts, 0)).Seconds()
	if f == store.Vehicles {
		p.Metrics.Emit(map[string]any{"feed": "vp", "ts": ts},
			metrics.Metric{Name: "FeedAgeSeconds", Unit: "Seconds", Value: age},
			metrics.Metric{Name: "Vehicles", Unit: "Count", Value: float64(count)})
	}
	// The feed often hasn't moved since the last poll; keep only new snapshots.
	if ts == p.Last[f] {
		return false, nil
	}
	z, err := feed.Gzip(body)
	if err != nil {
		return false, err
	}
	if err := p.Sink.PutSnapshot(ctx, f, ts, z); err != nil {
		return false, fmt.Errorf("store %s %d: %w", f, ts, err)
	}
	p.Last[f] = ts
	p.Metrics.Emit(map[string]any{"feed": string(f), "ts": ts, "bytes": len(z), "items": count},
		metrics.Metric{Name: "SnapshotsWritten", Unit: "Count", Value: 1})
	return true, nil
}

// SleepCtx waits d, or returns the context's error if it ends first.
func SleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
