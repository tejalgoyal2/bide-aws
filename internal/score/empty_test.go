package score_test

import (
	"errors"
	"testing"

	"github.com/MobilityData/gtfs-realtime-bindings/golang/gtfs"
	"google.golang.org/protobuf/proto"

	"github.com/tejalgoyal2/bide-aws/internal/feed"
	"github.com/tejalgoyal2/bide-aws/internal/score"
)

// A day when the vehicle feed answered but carried no buses must not produce a
// scoreboard, nor settings for the days after it.
func TestDayWithoutBusesIsNotScored(t *testing.T) {
	vp, tu := syntheticDay(t)
	for i := range vp {
		raw, err := proto.Marshal(&gtfs.FeedMessage{Header: &gtfs.FeedHeader{GtfsRealtimeVersion: proto.String("1.0"), Timestamp: proto.Uint64(uint64(vp[i].TS))}})
		if err != nil {
			t.Fatal(err)
		}
		if vp[i].Z, err = feed.Gzip(raw); err != nil {
			t.Fatal(err)
		}
	}
	sum, err := score.Day(testDate, vp, tu, testParams, now)
	if !errors.Is(err, score.ErrNoArrivals) || sum != nil {
		t.Fatalf("got %v, %v; want ErrNoArrivals", sum, err)
	}
}
