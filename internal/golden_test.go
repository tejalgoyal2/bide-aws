package internal_test

// Cross-language tests: testdata/golden.json holds what bide's JavaScript
// (parity/reference) returns for fixed inputs; the Go port must return exactly
// the same. Regenerate with: node parity/golden.mjs > testdata/golden.json

import (
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/tejalgoyal2/bide-aws/internal/feed"
	"github.com/tejalgoyal2/bide-aws/internal/jsnum"
	"github.com/tejalgoyal2/bide-aws/internal/model"
	"github.com/tejalgoyal2/bide-aws/internal/svcday"
)

type golden struct {
	Rounding []struct {
		X, Round10, F2, F3, F4 float64
	}
	Windows []struct {
		Date string
		From int64
	}
	Hours []struct {
		T    float64
		Hour int
	}
	Params model.Params
	Models []struct {
		Made, S    float64
		Has        int
		PrevA, Ps  float64
		NextS      float64
		Official   float64
		NoW        bool
		Bide, Plus float64
		Features   []float64
	}
	Days []struct {
		Date            string
		FeedClockOffset float64
		Params          struct{ Fitted model.Params }
	}
	Blend    model.Params
	VpTs     int64
	Vehicles [][]any
	TuTs     int64
	Compact  string
}

func load(t *testing.T) golden {
	t.Helper()
	b, err := os.ReadFile("../testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func same(a, b float64) bool { return a == b || (math.IsInf(a, 0) && a == b) }

func TestRoundingMatchesJavaScript(t *testing.T) {
	for _, r := range load(t).Rounding {
		if got := jsnum.Round1(r.X); !same(got, r.Round10) {
			t.Errorf("Math.round(%v*10)/10: go %v, js %v", r.X, got, r.Round10)
		}
		for d, want := range map[int]float64{2: r.F2, 3: r.F3, 4: r.F4} {
			if got := jsnum.ToFixed(r.X, d); !same(got, want) {
				t.Errorf("(%v).toFixed(%d): go %v, js %v", r.X, d, got, want)
			}
		}
	}
}

func TestServiceDayWindowsMatchJavaScript(t *testing.T) {
	g := load(t)
	for _, w := range g.Windows {
		if from, _ := svcday.Window(w.Date); from != w.From {
			t.Errorf("%s: window starts %d in go, %d in js", w.Date, from, w.From)
		}
		// Every snapshot inside the window maps back to that service day.
		if d := svcday.Of(w.From); d != w.Date {
			t.Errorf("Of(%d) = %s, want %s", w.From, d, w.Date)
		}
		if d := svcday.Of(w.From - 1); d == w.Date {
			t.Errorf("Of(%d) = %s, a second before the window", w.From-1, d)
		}
	}
	for _, h := range g.Hours {
		if got := svcday.LocalHour(h.T); got != h.Hour {
			t.Errorf("local hour of %v: go %d, js %d", h.T, got, h.Hour)
		}
	}
}

func TestModelsMatchJavaScript(t *testing.T) {
	g := load(t)
	for i, m := range g.Models {
		p := g.Params
		if m.NoW {
			p.W = nil
		}
		b := model.BideAt(m.Made, m.S, m.Has == 1, m.PrevA, m.Ps, m.NextS, p)
		if !same(b, m.Bide) {
			t.Fatalf("case %d bide: go %v, js %v", i, b, m.Bide)
		}
		if got := model.PlusAt(m.Made, m.Official, b, m.S, p); !same(got, m.Plus) {
			t.Fatalf("case %d bide+: go %v, js %v", i, got, m.Plus)
		}
		for j, f := range model.Features(m.Made, m.Official, b, m.S) {
			if !same(f, m.Features[j]) {
				t.Fatalf("case %d feature %d: go %v, js %v", i, j, f, m.Features[j])
			}
		}
	}
}

func TestBlendParamsMatchesJavaScript(t *testing.T) {
	g := load(t)
	days := make([]model.Day, len(g.Days))
	for i, d := range g.Days {
		f := d.Params.Fitted
		days[i] = model.Day{Date: d.Date, Fitted: &f, FeedClockOffset: d.FeedClockOffset}
	}
	got, _ := json.Marshal(model.BlendParams(days, model.Defaults()))
	want, _ := json.Marshal(g.Blend)
	if string(got) != string(want) {
		t.Errorf("blend:\n go %s\n js %s", got, want)
	}
}

func TestDecodersMatchJavaScript(t *testing.T) {
	g := load(t)
	raw, _ := os.ReadFile("../testdata/vehicles.pb")
	ts, vs, err := feed.DecodeVehicles(raw)
	if err != nil {
		t.Fatal(err)
	}
	if ts != g.VpTs || len(vs) != len(g.Vehicles) {
		t.Fatalf("vehicles: go ts %d n %d, js ts %d n %d", ts, len(vs), g.VpTs, len(g.Vehicles))
	}
	for i, v := range vs {
		got, _ := json.Marshal([]any{v.ID, v.TripID, v.RouteID, v.StartDate, v.Seq, v.Status, v.TS})
		want, _ := json.Marshal(g.Vehicles[i])
		if string(got) != string(want) {
			t.Errorf("vehicle %d:\n go %s\n js %s", i, got, want)
		}
	}
	raw, _ = os.ReadFile("../testdata/trips.pb")
	ts, trips, err := feed.DecodeTrips(raw)
	if err != nil {
		t.Fatal(err)
	}
	compact, err := feed.CompactTrips(trips)
	if err != nil {
		t.Fatal(err)
	}
	if ts != g.TuTs || string(compact) != g.Compact {
		t.Errorf("trip updates differ from bide's stored form (ts go %d js %d)", ts, g.TuTs)
	}
	back, err := feed.ParseCompact(compact)
	if err != nil || len(back) != len(trips) {
		t.Fatalf("round trip: %v, %d of %d", err, len(back), len(trips))
	}
}
