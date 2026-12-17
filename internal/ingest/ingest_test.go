package ingest

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/tejalgoyal2/bide-aws/internal/feed"
	"github.com/tejalgoyal2/bide-aws/internal/metrics"
	"github.com/tejalgoyal2/bide-aws/internal/store"
)

type fakeFeeds struct {
	vp, tu []byte
	fail   bool
}

func (f *fakeFeeds) Get(_ context.Context, url string) ([]byte, error) {
	if f.fail {
		return nil, errors.New("feed down")
	}
	if url == feed.TripsURL {
		return f.tu, nil
	}
	return f.vp, nil
}

type memSink struct{ puts []string }

func (m *memSink) PutSnapshot(_ context.Context, f store.Feed, ts int64, _ []byte) error {
	m.puts = append(m.puts, string(f))
	return nil
}

func poller(t *testing.T, f *fakeFeeds, s Sink) (*Poller, *bytes.Buffer) {
	t.Helper()
	var log bytes.Buffer
	clock := time.Unix(1797493500, 0)
	return &Poller{
		Feeds: f, Sink: s, Metrics: &metrics.Emitter{Namespace: "bide/test", Out: &log},
		Now:   func() time.Time { return clock },
		Sleep: func(context.Context, time.Duration) error { clock = clock.Add(10 * time.Second); return nil },
	}, &log
}

func fixtures(t *testing.T) *fakeFeeds {
	vp, err := os.ReadFile("../../testdata/vehicles.pb")
	if err != nil {
		t.Fatal(err)
	}
	tu, err := os.ReadFile("../../testdata/trips.pb")
	if err != nil {
		t.Fatal(err)
	}
	return &fakeFeeds{vp: vp, tu: tu}
}

func TestUnchangedFeedIsWrittenOnce(t *testing.T) {
	sink := &memSink{}
	p, log := poller(t, fixtures(t), sink)
	res, err := p.Run(context.Background(), 6, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// Six vehicle polls and one trip poll, but the vehicle feed never moved.
	if res.Polls != 7 || res.Written != 2 || len(sink.puts) != 2 {
		t.Fatalf("polls %d written %d puts %v", res.Polls, res.Written, sink.puts)
	}
	// A second run in the same warm container writes nothing new.
	res, _ = p.Run(context.Background(), 6, 10*time.Second)
	if res.Written != 0 {
		t.Fatalf("second run wrote %d", res.Written)
	}
	if !bytes.Contains(log.Bytes(), []byte(`"Namespace":"bide/test"`)) || !bytes.Contains(log.Bytes(), []byte(`"FeedAgeSeconds"`)) {
		t.Fatalf("no EMF metrics in %s", log.String())
	}
}

func TestEveryPollFailingFailsTheRun(t *testing.T) {
	p, log := poller(t, &fakeFeeds{fail: true}, &memSink{})
	res, err := p.Run(context.Background(), 2, 10*time.Second)
	if err == nil || res.Errors != 3 {
		t.Fatalf("err %v errors %d", err, res.Errors)
	}
	if !bytes.Contains(log.Bytes(), []byte(`"PollErrors":1`)) {
		t.Fatal("poll errors not counted")
	}
}

func TestRunStopsWhenOutOfTime(t *testing.T) {
	sink := &memSink{}
	p, _ := poller(t, fixtures(t), sink)
	calls := 0
	p.Sleep = func(context.Context, time.Duration) error {
		calls++
		return context.DeadlineExceeded
	}
	res, err := p.Run(context.Background(), 6, 10*time.Second)
	if err != nil || calls != 1 || res.Polls != 2 {
		t.Fatalf("err %v sleeps %d polls %d", err, calls, res.Polls)
	}
}
