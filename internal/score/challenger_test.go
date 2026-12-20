package score_test

import (
	"compress/gzip"
	"encoding/csv"
	"encoding/json"
	"math"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/MobilityData/gtfs-realtime-bindings/golang/gtfs"
	"google.golang.org/protobuf/proto"

	"github.com/tejalgoyal2/bide-aws/internal/challenger"
	"github.com/tejalgoyal2/bide-aws/internal/dirstore"
	"github.com/tejalgoyal2/bide-aws/internal/feed"
	"github.com/tejalgoyal2/bide-aws/internal/jsnum"
	"github.com/tejalgoyal2/bide-aws/internal/model"
	"github.com/tejalgoyal2/bide-aws/internal/score"
	"github.com/tejalgoyal2/bide-aws/internal/store"
	"github.com/tejalgoyal2/bide-aws/internal/svcday"
)

const testDate = "2026-12-19"

// syntheticDay writes a small made-up service day: 24 trips on three routes the
// model knows and one it doesn't, every stop's real arrival a known number of
// seconds after the timetable, predictions off by a deterministic wobble.
func syntheticDay(t *testing.T) (vp, tu []score.Snapshot) {
	t.Helper()
	from, _ := svcday.Window(testDate)
	t0 := from + 8*3600
	routes := []string{"1-VIC", "6A-VIC", "95-VIC", "999-VIC"}
	const nTrips, nStops = 24, 12
	zip := func(b []byte) []byte {
		z, err := feed.Gzip(b)
		if err != nil {
			t.Fatal(err)
		}
		return z
	}
	for tau := t0; tau < t0+nTrips*200+nStops*140+300; tau += 30 {
		msg := &gtfs.FeedMessage{Header: &gtfs.FeedHeader{GtfsRealtimeVersion: proto.String("2.0"), Timestamp: proto.Uint64(uint64(tau))}}
		var trips []feed.Trip
		for i := 0; i < nTrips; i++ {
			start := t0 + int64(i)*200
			sched := func(k int) int64 { return start + int64(k-1)*100 }
			delay := func(k int) int64 { return 20 + int64(3*k) + int64((i*7+k*13)%30) }
			arrive := func(k int) int64 { return sched(k) + delay(k) }
			// The vehicle's report: it names the next stop it hasn't reached.
			next := 1
			for next <= nStops && arrive(next) <= tau {
				next++
			}
			if tau < start-60 || next > nStops+1 || tau > arrive(nStops)+60 {
				continue
			}
			route := routes[i%len(routes)]
			trip := "T" + strconv.Itoa(i)
			td := &gtfs.TripDescriptor{TripId: &trip, RouteId: &route, StartDate: proto.String("20261219")}
			msg.Entity = append(msg.Entity, &gtfs.FeedEntity{Id: &trip, Vehicle: &gtfs.VehiclePosition{
				Trip: td, CurrentStopSequence: proto.Uint32(uint32(next)), CurrentStatus: gtfs.VehiclePosition_IN_TRANSIT_TO.Enum(),
				Timestamp: proto.Uint64(uint64(tau)),
			}})
			var stops []int64
			for k := max(1, next-1); k <= nStops; k++ {
				pred := delay(k) + int64((k*5+i)%17) - 8
				stops = append(stops, int64(k), sched(k)+pred, pred)
			}
			trips = append(trips, feed.Trip{TripID: trip, RouteID: route, StartDate: "20261219", Vehicle: "V" + strconv.Itoa(i), TS: tau, Stops: stops})
		}
		raw, err := proto.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		vp = append(vp, score.Snapshot{TS: tau, Z: zip(raw)})
		c, err := feed.CompactTrips(trips)
		if err != nil {
			t.Fatal(err)
		}
		tu = append(tu, score.Snapshot{TS: tau, Z: zip(c)})
	}
	return vp, tu
}

var testParams = model.Params{Rho: 0.95, Gamma: 0.5, Beta: 2, W: [][]float64{{5, 0.9, 0.05, 0}, {5, 0.9, 0.05, 0}, {5, 0.9, 0.05, 0}, {5, 0.9, 0.05, 0}, {5, 0.9, 0.05, 0}, {5, 0.9, 0.05, 0}}}

var now = time.Date(2026, 12, 20, 4, 0, 0, 0, time.UTC)

// A model supplied adds the challenger and changes nothing else.
func TestChallengerIsAdditive(t *testing.T) {
	vp, tu := syntheticDay(t)
	ch, err := challenger.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	plain, err := score.Day(testDate, vp, tu, testParams, now)
	if err != nil || plain == nil {
		t.Fatal(err)
	}
	if plain.Challenger != nil {
		t.Fatal("challenger present without a model")
	}
	with, err := score.Day(testDate, vp, tu, testParams, now, score.WithChallenger(ch))
	if err != nil || with.Challenger == nil {
		t.Fatal(err)
	}
	if with.Events < 500 {
		t.Fatalf("only %d events: the synthetic day is too thin", with.Events)
	}
	c := with.Challenger
	if c.Overall.N != with.Events || c.Overall.N != with.Overall.Official.N || c.Model != ch.ID || len(c.Trained) != 2 {
		t.Fatalf("challenger covers %d of %d events, model %q", c.Overall.N, with.Events, c.Model)
	}
	if len(c.Buckets) != 6 || len(c.LeadBands) != 6 || c.LeadBands[5].Hi != nil {
		t.Fatalf("bands: %d buckets, %d lead bands", len(c.Buckets), len(c.LeadBands))
	}
	with.Challenger = nil
	a, _ := json.Marshal(plain)
	b, _ := json.Marshal(with)
	if string(a) != string(b) {
		t.Fatal("scoring with the challenger changed the other predictors' output")
	}
}

// The Day scorer and the features export must give the model the same inputs:
// re-predict from the exported CSV, as ml/train.py reads it, and compare.
func TestChallengerMatchesExport(t *testing.T) {
	vp, tu := syntheticDay(t)
	ch, err := challenger.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	sum, err := score.Day(testDate, vp, tu, testParams, now, score.WithChallenger(ch))
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir() + "/f.csv.gz"
	n, err := score.Features(testDate, vp, tu, testParams, out)
	if err != nil || n != sum.Events {
		t.Fatalf("export: %d rows (%v), scorer %d events", n, err, sum.Events)
	}
	mae, rows := exportMAE(t, ch, out)
	if rows != n {
		t.Fatalf("read %d rows", rows)
	}
	if got := jsnum.Round1(mae); got != sum.Challenger.Overall.MAE {
		t.Fatalf("MAE from the export %v (%v), from the scorer %v", got, mae, sum.Challenger.Overall.MAE)
	}
	t.Logf("synthetic day: %d events, challenger MAE %.4f s, official %.1f", n, mae, sum.Overall.Official.MAE)
}

func exportMAE(t *testing.T, ch *challenger.Model, path string) (mae float64, rows int) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	r := csv.NewReader(z)
	head, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	col := map[string]int{}
	for i, h := range head {
		col[h] = i
	}
	x := make([]float64, len(ch.GBT.Features))
	var sum float64
	for {
		rec, err := r.Read()
		if err != nil {
			break
		}
		num := func(name string) float64 {
			if rec[col[name]] == "" {
				return math.NaN()
			}
			v, err := strconv.ParseFloat(rec[col[name]], 64)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		for j, name := range ch.GBT.Features {
			switch name {
			case "route_code":
				x[j] = ch.RouteCode(rec[col["route"]])
			case "bide_lead":
				x[j] = num("bide") - num("made")
			default:
				x[j] = num(name)
			}
			x[j] = float64(float32(x[j]))
		}
		pred := num("official") + num("off") + ch.GBT.Predict(x)
		sum += math.Abs(pred - num("A"))
		rows++
	}
	return sum / float64(rows), rows
}

// The recorded test day of bide-ml phase 1: 2026-12-19 with 12-18's fitted
// settings must give the challenger MAE phase 1 measured in Python, 67.15 s
// (67.1459 unrounded; Stats rounds to 0.1). The recordings are local and
// never committed, so this runs only where they exist, and only when asked
// (BIDE_RECORDED=1): it takes half a minute.
func TestChallengerRecordedDay(t *testing.T) {
	if os.Getenv("BIDE_RECORDED") == "" {
		t.Skip("set BIDE_RECORDED=1 to score the recorded day")
	}
	paramsJSON, err := os.ReadFile("../../ml/out/fitted-18.json")
	if err != nil {
		t.Skip("no ml/out/fitted-18.json")
	}
	d := dirstore.Dir("../../data")
	from, to := svcday.Window(testDate)
	read := func(f store.Feed) []score.Snapshot {
		s, err := d.Snapshots(f, from, to)
		if err != nil || len(s) == 0 {
			t.Skip("no recorded snapshots for " + testDate)
		}
		return score.FromStore(s)
	}
	vp, tu := read(store.Vehicles), read(store.Trips)
	var p model.Params
	if err := json.Unmarshal(paramsJSON, &p); err != nil {
		t.Fatal(err)
	}
	ch, err := challenger.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	sum, err := score.Day(testDate, vp, tu, p, now, score.WithChallenger(ch))
	if err != nil {
		t.Fatal(err)
	}
	if sum.Events != 2320298 || sum.Challenger.Overall.MAE != 67.1 || sum.Overall.Official.MAE != 75.8 || sum.Overall.BidePlus.MAE != 72.2 {
		t.Fatalf("events %d, challenger %v, official %v, bide+ %v", sum.Events, sum.Challenger.Overall.MAE, sum.Overall.Official.MAE, sum.Overall.BidePlus.MAE)
	}
}
