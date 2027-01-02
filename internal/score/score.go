// Package score is bide's honest scoreboard for one service day, ported from
// bide's pipeline/score.mjs:
//
//  1. Take the day's recorded snapshots.
//  2. Work out when each bus actually reached each stop, from its reported stop
//     sequence and status (the midpoint of the two reports either side of
//     reaching the stop; anything less certain than +/-45 s is dropped).
//  3. Every BC Transit prediction made before a bus arrived becomes an event:
//     (trip, stop, moment made, lead time). Every predictor answers every
//     event, so all are scored on exactly the same set:
//     official  BC Transit's own predicted time
//     schedule  the timetable (implied by the feed: predicted time - delay)
//     bide      bide's model, using only what was known at that moment
//     bide+     a blend of the three, with weights learned on earlier days
//  4. Score by lead time, hour and route, and fit the model's settings on this
//     day for use on the next.
//
// The port keeps the original's order of operations wherever floating-point
// sums depend on it, so the two agree on the same data (see parity/).
package score

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tejalgoyal2/bide-aws/internal/feed"
	"github.com/tejalgoyal2/bide-aws/internal/jsnum"
	"github.com/tejalgoyal2/bide-aws/internal/model"
	"github.com/tejalgoyal2/bide-aws/internal/store"
	"github.com/tejalgoyal2/bide-aws/internal/svcday"
)

// Snapshot is one recorded feed snapshot: its feed timestamp and its gzipped
// body (raw protobuf for vehicles, compact JSON for trips). Bodies stay gzipped
// until Day reads them, one at a time: a day of them unzipped is several times
// the 512 MB a function gets.
type Snapshot struct {
	TS int64
	Z  []byte
}

// Stats summarise one predictor's errors (predicted minus actual, seconds).
type Stats struct {
	N        int     `json:"n"`
	MAE      float64 `json:"mae"`
	RMSE     float64 `json:"rmse"`
	Bias     float64 `json:"bias"`
	Within60 float64 `json:"within60"`
	P90      float64 `json:"p90"`
}

// Scores are every predictor's stats on one set of events.
type Scores struct {
	Official      *Stats `json:"official"`
	OfficialFixed *Stats `json:"officialFixed"`
	Schedule      *Stats `json:"schedule"`
	Bide          *Stats `json:"bide"`
	BidePlus      *Stats `json:"bidePlus"`
}

// Bucket is the scores for one band of lead time, in minutes.
type Bucket struct {
	Lo int `json:"lo"`
	Hi int `json:"hi"`
	Scores
}

// Slice is mean absolute error per predictor for one hour or route.
type Slice struct {
	Hour     *int    `json:"hour,omitempty"`
	Route    string  `json:"route,omitempty"`
	N        int     `json:"n"`
	Official float64 `json:"official"`
	Bide     float64 `json:"bide"`
	BidePlus float64 `json:"bidePlus"`
	Schedule float64 `json:"schedule"`
}

// Summary is one scored service day, as bide's scoreboard stores it.
type Summary struct {
	Generated       string   `json:"generated"`
	PartialFrom     *int64   `json:"partialFrom"`
	Window          [2]int64 `json:"window"`
	Snapshots       Counts   `json:"snapshots"`
	Arrivals        int      `json:"arrivals"`
	Trips           int      `json:"trips"`
	Events          int      `json:"events"`
	DroppedBlank    int      `json:"droppedBlank"`
	FeedClockOffset float64  `json:"feedClockOffset"`
	Params          struct {
		Used   model.Params `json:"used"`
		Fitted model.Params `json:"fitted"`
	} `json:"params"`
	Overall Scores   `json:"overall"`
	Buckets []Bucket `json:"buckets"`
	ByHour  []Slice  `json:"byHour"`
	ByRoute []Slice  `json:"byRoute"`
	Method  string   `json:"method"`
	// Challenger is bide-ml's shadow predictor, present only when a model was supplied.
	Challenger *ChallengerSummary `json:"challenger,omitempty"`
}

// Counts are how many snapshots of each feed the day had.
type Counts struct {
	Vehicles    int `json:"vehicles"`
	Predictions int `json:"predictions"`
}

const method = "Arrivals: midpoint of the two vehicle reports either side of reaching a stop (kept when within +/-45 s). " +
	"Events: every BC Transit prediction made 0-30 min before the observed arrival. All predictors are scored on the same events. " +
	"bide uses only reports already received when the prediction was made, and parameters fitted on an earlier day."

var buckets = [][2]int{{0, 2}, {2, 5}, {5, 10}, {10, 15}, {15, 20}, {20, 30}}

type report struct {
	t, seq int64
	status int32
	known  int64
}

type arrival struct {
	a, unc float64
	known  int64
}

type snapTrip struct {
	tripID, routeID string
	stops           []int64
}

// events are flat columns, one row per scored prediction: a full day holds
// about three million, and the scorer runs in 512 MB. What one trip's
// predictions in one snapshot share (when they were made, what bide knew then,
// the feed's clock offset, the route) is stored once, in a group; a row keeps
// only its own arrival, prediction, timetable time and hour.
type events struct {
	A, official, sched []float64
	group              []int32
	hour               []int8
	groups             []group
	routes             []string // in order of first appearance
	// Kept only for the features export: each row's trip (index into trips) and stop sequence.
	trip, seq []int32
	pos, tot  []int16 // stop's place in the snapshot's stop list, and its length
	trips     []string
}

type group struct {
	made, off, prevA, prevSched, nextSched float64
	has                                    bool
	route                                  int32
}

func (ev *events) g(i int) *group     { return &ev.groups[ev.group[i]] }
func (ev *events) made(i int) float64 { return ev.groups[ev.group[i]].made }
func (ev *events) off(i int) float64  { return ev.groups[ev.group[i]].off }

// bide is bide's prediction for event i under p.
func (ev *events) bide(i int, p model.Params) float64 {
	g := ev.g(i)
	o := g.off
	next := 0.0
	if g.nextSched != 0 {
		next = g.nextSched + o
	}
	return model.BideAt(g.made, ev.sched[i]+o, g.has, g.prevA, g.prevSched+o, next, p)
}

// bidePlus is bide+'s prediction for event i under p.
func (ev *events) bidePlus(i int, p model.Params) float64 {
	o := ev.off(i)
	b := 0.0
	if p.W != nil {
		b = ev.bide(i, p)
	}
	return model.PlusAt(ev.made(i), ev.official[i]+o, b, ev.sched[i]+o, p)
}

// h is how far ahead of the arrival the prediction was made, in seconds.
func (ev *events) h(i int) float64 { return ev.A[i] - ev.made(i) }

// ErrNoArrivals means the day was recorded but no prediction could be checked:
// the vehicle feed kept answering with no buses in it, as BC Transit's did from
// the evening of 2026-12-31. Such a day gets no scoreboard. Settings "fitted" on
// zero events are just the first corner of the search grid, and storing them
// would feed them into the next three days' predictions.
var ErrNoArrivals = errors.New("no arrivals observed, so nothing to score")

// Day scores one service day. vp and tu must be in feed-timestamp order.
// It returns nil when nothing was recorded for the day, and ErrNoArrivals when
// no bus was seen to arrive anywhere.
func Day(date string, vp, tu []Snapshot, params model.Params, now time.Time, opts ...Option) (*Summary, error) {
	var o options
	for _, f := range opts {
		f(&o)
	}
	from, to := svcday.Window(date)
	if len(vp) == 0 || len(tu) == 0 {
		return nil, nil
	}
	b, err := build(date, vp, tu, o.ch != nil)
	if err != nil {
		return nil, err
	}
	ev, arrivals, nArr, blank, offsetSnaps := b.ev, b.arrivals, b.nArr, b.blank, b.offsetSnaps
	routeIdx := b.routeIdx

	n := len(ev.A)
	if n == 0 {
		return nil, ErrNoArrivals
	}

	bide := ev.bide
	features := func(i int, p model.Params) []float64 {
		o := ev.off(i)
		return model.Features(ev.made(i), ev.official[i]+o, bide(i, p), ev.sched[i]+o)
	}
	bidePlus := ev.bidePlus

	// Each predictor's errors go through one shared buffer, one predictor at a
	// time; stats sorts it in place.
	buf := make([]float64, 0, n)
	score := func(keep func(int) bool, p model.Params) Scores {
		one := func(err func(int) float64) *Stats {
			buf = buf[:0]
			for i := 0; i < n; i++ {
				if keep(i) {
					buf = append(buf, err(i))
				}
			}
			return stats(buf)
		}
		return Scores{
			one(func(i int) float64 { return ev.official[i] - ev.A[i] }),
			one(func(i int) float64 { return ev.official[i] + ev.off(i) - ev.A[i] }),
			one(func(i int) float64 { return ev.sched[i] - ev.A[i] }),
			one(func(i int) float64 { return bide(i, p) - ev.A[i] }),
			one(func(i int) float64 { return bidePlus(i, p) - ev.A[i] }),
		}
	}

	sum := &Summary{
		Generated: now.UTC().Format("2006-01-02T15:04:05.000Z"),
		Window:    [2]int64{from, to},
		Snapshots: Counts{Vehicles: len(vp), Predictions: len(tu)},
		Arrivals:  nArr,
		Trips:     len(arrivals),
		Events:    n,
		Method:    method,
	}
	sum.DroppedBlank = blank
	if offsetSnaps > 0 {
		sum.FeedClockOffset = jsnum.ToFixed(float64(offsetSnaps)/float64(len(tu)), 3)
	}
	if first := vp[0].TS; first-from > 3600 {
		sum.PartialFrom = &first
	}
	sum.Params.Used = params

	for _, b := range buckets {
		lo, hi := float64(b[0]*60), float64(b[1]*60)
		sum.Buckets = append(sum.Buckets, Bucket{Lo: b[0], Hi: b[1], Scores: score(func(i int) bool { h := ev.h(i); return h > lo && h <= hi }, params)})
	}
	sum.Overall = score(func(int) bool { return true }, params)
	if o.ch != nil {
		if sum.Challenger, err = scoreChallenger(b, date, o.ch, params, buf); err != nil {
			return nil, err
		}
	}
	sum.ByHour = []Slice{}
	for h := 0; h < 24; h++ {
		s := score(func(i int) bool { return int(ev.hour[i]) == h }, params)
		if s.Official != nil {
			hour := h
			sum.ByHour = append(sum.ByHour, Slice{Hour: &hour, N: s.Official.N, Official: s.Official.MAE, Bide: s.Bide.MAE, BidePlus: s.BidePlus.MAE, Schedule: s.Schedule.MAE})
		}
	}
	sum.ByRoute = []Slice{}
	perRoute := make([]int, len(ev.routes))
	for i := range ev.group {
		perRoute[ev.g(i).route]++
	}
	for _, route := range jsKeyOrder(ev.routes) {
		ri := routeIdx[route]
		if perRoute[ri] < 200 {
			continue
		}
		s := score(func(i int) bool { return ev.g(i).route == ri }, params)
		sum.ByRoute = append(sum.ByRoute, Slice{Route: strings.Replace(route, "-VIC", "", 1), N: s.Official.N, Official: s.Official.MAE, Bide: s.Bide.MAE, BidePlus: s.BidePlus.MAE, Schedule: s.Schedule.MAE})
	}
	sort.SliceStable(sum.ByRoute, func(i, j int) bool { return sum.ByRoute[i].Official > sum.ByRoute[j].Official })

	// Fit tomorrow's settings on today: a coarse grid over a sample of events.
	fitted, best := params, math.Inf(1)
	fitted.From = ""
	stride := max(1, n/150000)
	for rho := 0.7; rho <= 1.0001; rho += 0.05 {
		for gamma := 0.0; gamma <= 1.0001; gamma += 0.2 {
			for beta := 0.0; beta <= 16; beta += 2 {
				p := model.Params{Rho: rho, Gamma: gamma, Beta: beta}
				ae := 0.0
				for i := 0; i < n; i += stride {
					ae += math.Abs(bide(i, p) - ev.A[i])
				}
				if ae < best {
					best = ae
					fitted = model.Params{Rho: jsnum.ToFixed(rho, 2), Gamma: jsnum.ToFixed(gamma, 1), Beta: beta}
				}
			}
		}
	}
	// bide+ weights, per lead band, on the same sample, using the bide settings
	// just fitted (that is what tomorrow's bide+ will see).
	type band struct {
		X [][]float64
		y []float64
	}
	bands := make([]band, len(model.LeadBands))
	for i := 0; i < n; i += stride {
		b := &bands[model.Band(math.Max(0, ev.official[i]+ev.off(i)-ev.made(i)))]
		b.X = append(b.X, features(i, fitted))
		b.y = append(b.y, ev.A[i]-ev.made(i))
	}
	// When the feed carries no delays, official and timetable are the same number
	// and their weights can't be told apart: the timetable is left out.
	withDelay := 0
	for i := 0; i < n; i += stride {
		if math.Abs(ev.official[i]-ev.sched[i]) > 30 {
			withDelay++
		}
	}
	sampled := (n + stride - 1) / stride
	useSched := float64(withDelay) > 0.05*float64(sampled)
	fitted.W = make([][]float64, len(bands))
	for bi, b := range bands {
		if len(b.X) < 200 {
			continue
		}
		X := b.X
		if !useSched {
			X = make([][]float64, len(b.X))
			for i, x := range b.X {
				X[i] = x[:3]
			}
		}
		w := fitL1(X, b.y)
		if !useSched {
			w = append(w, 0)
		}
		for j := range w {
			w[j] = jsnum.ToFixed(w[j], 4)
		}
		fitted.W[bi] = w
	}
	sum.Params.Fitted = fitted
	return sum, nil
}

// stats are the error summary bide's scoreboard shows, or nil for no errors.
// It overwrites errs with their absolute values, sorted.
func stats(errs []float64) *Stats {
	n := len(errs)
	if n == 0 {
		return nil
	}
	var ae, se, b float64
	w := 0
	abs := errs
	for i, e := range errs {
		a := math.Abs(e)
		ae += a
		se += float64(e * e)
		b += e
		if a <= 60 {
			w++
		}
		abs[i] = a
	}
	sort.Float64s(abs)
	fn := float64(n)
	return &Stats{
		N:        n,
		MAE:      jsnum.Round1(ae / fn),
		RMSE:     jsnum.Round1(math.Sqrt(se / fn)),
		Bias:     jsnum.Round1(b / fn),
		Within60: jsnum.Round1((100 * float64(w)) / fn),
		P90:      jsnum.Round1(abs[int(math.Floor(fn*0.9))]),
	}
}

// fitL1 is least absolute error by iteratively reweighted least squares.
func fitL1(X [][]float64, y []float64) []float64 {
	k := len(X[0])
	var w []float64
	for it := 0; it < 12; it++ {
		A := make([][]float64, k)
		for a := range A {
			A[a] = make([]float64, k+1)
		}
		for n, x := range X {
			r := 1.0
			if w != nil {
				s := 0.0
				for j, v := range x {
					s += float64(v * w[j])
				}
				r = math.Abs(y[n] - s)
			}
			q := 1 / math.Max(r, 10)
			for a := 0; a < k; a++ {
				for b := 0; b < k; b++ {
					A[a][b] += float64(float64(q*x[a]) * x[b])
				}
				A[a][k] += float64(float64(q*x[a]) * y[n])
			}
		}
		for a := 0; a < k; a++ {
			A[a][a] += 1e-3 // a whisker of ridge for stability
		}
		for c := 0; c < k; c++ {
			piv := c
			for r := c + 1; r < k; r++ {
				if math.Abs(A[r][c]) > math.Abs(A[piv][c]) {
					piv = r
				}
			}
			A[c], A[piv] = A[piv], A[c]
			for r := 0; r < k; r++ {
				if r == c {
					continue
				}
				f := A[r][c] / A[c][c]
				for j := c; j <= k; j++ {
					A[r][j] -= float64(f * A[c][j])
				}
			}
		}
		w = make([]float64, k)
		for a := 0; a < k; a++ {
			w[a] = A[a][k] / A[a][a]
		}
	}
	return w
}

// jsKeyOrder is the order a JavaScript object lists keys counted from xs:
// integer-like keys ascending first, then the rest in first-seen order.
func jsKeyOrder(xs []string) []string {
	seen := map[string]bool{}
	var ints []uint64
	var rest []string
	intKey := map[uint64]string{}
	for _, x := range xs {
		if seen[x] {
			continue
		}
		seen[x] = true
		if v, err := strconv.ParseUint(x, 10, 32); err == nil && strconv.FormatUint(v, 10) == x && v < math.MaxUint32 {
			ints = append(ints, v)
			intKey[v] = x
		} else {
			rest = append(rest, x)
		}
	}
	sort.Slice(ints, func(i, j int) bool { return ints[i] < ints[j] })
	out := make([]string, 0, len(seen))
	for _, v := range ints {
		out = append(out, intKey[v])
	}
	return append(out, rest...)
}

// FromStore turns stored snapshots into scorer input.
func FromStore(snaps []store.Snapshot) []Snapshot {
	out := make([]Snapshot, len(snaps))
	for i, s := range snaps {
		out[i] = Snapshot{TS: s.TS, Z: s.Z}
	}
	return out
}

// built is everything Day works out from the day's snapshots before scoring:
// the observed arrivals and the events. The features export reads it too.
type built struct {
	ev          events
	obs         map[string][]report
	tripRoute   map[string]string
	sched       map[string]map[int64]int64
	arrivals    map[string]map[int64]arrival
	nArr        int
	blank       int
	offsetSnaps int
	routeIdx    map[string]int32
}

// build is steps 2 and 3 of Day. keep also records, per event, its trip and
// stop sequence (the features export needs them; the scorer does not).
func build(date string, vp, tu []Snapshot, keep bool) (*built, error) {
	service := strings.ReplaceAll(date, "-", "")

	// --- 2. observed arrivals ---------------------------------------------------
	// Each vehicle report, deduplicated, with the first snapshot that carried it:
	// that is when the information became known.
	obs := map[string][]report{}
	var obsOrder []string
	for _, row := range vp {
		body, err := feed.Gunzip(row.Z)
		if err != nil {
			return nil, fmt.Errorf("vehicle snapshot %d: %w", row.TS, err)
		}
		_, vs, err := feed.DecodeVehicles(body)
		if err != nil {
			return nil, fmt.Errorf("vehicle snapshot %d: %w", row.TS, err)
		}
		for _, v := range vs {
			if v.TripID == "" || v.Seq < 0 || v.TS == 0 {
				continue
			}
			if v.StartDate != "" && v.StartDate != service {
				continue // another day's run of the same trip id
			}
			list, ok := obs[v.TripID]
			if !ok {
				obsOrder = append(obsOrder, v.TripID)
			}
			if n := len(list); n > 0 && list[n-1].t == v.TS {
				continue
			}
			obs[v.TripID] = append(list, report{t: v.TS, seq: v.Seq, status: v.Status, known: row.TS})
		}
	}

	// Trip updates, expanded: per snapshot, per trip, [seq, time, delay] triples.
	// A day of them expanded doesn't fit in memory, so each snapshot is expanded
	// twice: here for the timetable, and again below for its events.
	type snapshot struct {
		ts    int64
		trips []snapTrip
	}
	expand := func(row Snapshot) (snapshot, error) {
		body, err := feed.Gunzip(row.Z)
		if err != nil {
			return snapshot{}, fmt.Errorf("trip snapshot %d: %w", row.TS, err)
		}
		trips, err := feed.ParseCompact(body)
		if err != nil {
			return snapshot{}, fmt.Errorf("trip snapshot %d: %w", row.TS, err)
		}
		s := snapshot{ts: row.TS}
		for _, t := range trips {
			// Late at night the feed already carries tomorrow's run of the same
			// trip id; only this service day's runs count.
			if t.StartDate != "" && t.StartDate != service {
				continue
			}
			stops := make([]int64, 0, len(t.Deltas))
			var sq, tm, dl int64
			for i := 0; i+2 < len(t.Deltas); i += 3 {
				sq += t.Deltas[i]
				tm += t.Deltas[i+1]
				dl += t.Deltas[i+2]
				stops = append(stops, sq, tm, dl)
			}
			s.trips = append(s.trips, snapTrip{tripID: t.TripID, routeID: t.RouteID, stops: stops})
		}
		return s, nil
	}
	sched := map[string]map[int64]int64{} // trip -> seq -> scheduled time
	tripRoute := map[string]string{}
	for _, row := range tu {
		s, err := expand(row)
		if err != nil {
			return nil, err
		}
		for _, st := range s.trips {
			tripRoute[st.tripID] = st.routeID
			sm := sched[st.tripID]
			if sm == nil {
				sm = map[int64]int64{}
				sched[st.tripID] = sm
			}
			for i := 0; i+2 < len(st.stops); i += 3 {
				sm[st.stops[i]] = st.stops[i+1] - st.stops[i+2]
			}
		}
	}

	arrivals := map[string]map[int64]arrival{}
	for _, tripID := range obsOrder {
		list := obs[tripID]
		sort.SliceStable(list, func(i, j int) bool { return list[i].t < list[j].t })
		seqs := make([]int64, 0, len(sched[tripID]))
		for s := range sched[tripID] {
			seqs = append(seqs, s)
		}
		if len(seqs) < 2 {
			continue
		}
		sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
		m := map[int64]arrival{}
		for _, k := range seqs[1:] {
			i := -1
			for j, o := range list {
				if o.seq > k || (o.seq == k && o.status == 1) {
					i = j
					break
				}
			}
			if i <= 0 {
				continue
			}
			t1, t2 := list[i-1].t, list[i].t
			if t2-t1 > 90 {
				continue
			}
			m[k] = arrival{a: float64(t1+t2) / 2, unc: float64(t2-t1) / 2, known: list[i].known}
		}
		if len(m) > 0 {
			arrivals[tripID] = m
		}
	}
	nArr := 0
	for _, m := range arrivals {
		nArr += len(m)
	}

	// --- 3. events ----------------------------------------------------------------
	// The feed's clock. On 2026-11-01, when clocks fell back, BC Transit's feed
	// shifted every timetable and prediction an hour into the future. Buses that
	// were just seen at a stop reveal it: their apparent delay is about -1 h.
	// Per snapshot, the median apparent delay of recently seen buses, rounded to
	// whole hours, is the offset. Only past reports are used.
	clockOffset := func(s snapshot) float64 {
		var d []float64
		for _, st := range s.trips {
			arr, sm := arrivals[st.tripID], sched[st.tripID]
			if arr == nil {
				continue
			}
			pj, pA := int64(-1), 0.0
			for seq, a := range arr {
				if _, ok := sm[seq]; a.known <= s.ts && seq > pj && ok {
					pj, pA = seq, a.a
				}
			}
			if pj >= 0 && float64(s.ts)-pA < 600 {
				d = append(d, pA-float64(sm[pj]))
			}
		}
		if len(d) < 10 {
			return 0
		}
		sort.Float64s(d)
		h := jsnum.Round(d[len(d)>>1] / 3600)
		if math.Abs(h) == 1 {
			return h * 3600
		}
		return 0
	}

	blank, offsetSnaps := 0, 0
	var ev events
	routeIdx := map[string]int32{}
	tripIdx := map[string]int32{}
	for _, row := range tu {
		s, err := expand(row)
		if err != nil {
			return nil, err
		}
		off := clockOffset(s)
		if off != 0 {
			offsetSnaps++
		}
		for _, st := range s.trips {
			arr := arrivals[st.tripID]
			if arr == nil {
				continue
			}
			sm := sched[st.tripID]
			// What bide knew at this moment: the latest stop this trip was seen to reach.
			pj, pA, pS := int64(-1), 0.0, 0.0
			for seq, a := range arr {
				if _, ok := sm[seq]; a.known <= s.ts && seq > pj && ok {
					pj, pA, pS = seq, a.a, float64(sm[seq])
				}
			}
			// The next stop's timetable time: if the bus hasn't got there by now,
			// it is at least (now - that time) late.
			nS, nSeq := 0.0, int64(math.MaxInt64)
			for seq, t := range sm {
				if seq > pj && seq < nSeq {
					nSeq, nS = seq, float64(t)
				}
			}
			gi := int32(-1)
			for i := 0; i+2 < len(st.stops); i += 3 {
				seq := st.stops[i]
				a, ok := arr[seq]
				if !ok || a.unc > 45 {
					continue
				}
				h := a.a - float64(s.ts)
				if h <= 0 || h > 1800 {
					continue
				}
				if pj >= seq {
					continue // the bus was already known to be past this stop
				}
				// A prediction with no usable time drops the event for every
				// predictor, and is counted.
				pt := st.stops[i+1]
				if pt == 0 || math.Abs(float64(pt)-a.a) > 3*3600 {
					blank++
					continue
				}
				if gi < 0 {
					r := tripRoute[st.tripID]
					if r == "" {
						r = "?"
					}
					ri, ok := routeIdx[r]
					if !ok {
						ri = int32(len(ev.routes))
						routeIdx[r] = ri
						ev.routes = append(ev.routes, r)
					}
					gi = int32(len(ev.groups))
					ev.groups = append(ev.groups, group{made: float64(s.ts), off: off, prevA: pA, prevSched: pS, nextSched: nS, has: pj >= 0, route: ri})
				}
				ev.A = append(ev.A, a.a)
				ev.official = append(ev.official, float64(pt))
				ev.sched = append(ev.sched, float64(pt-st.stops[i+2]))
				ev.group = append(ev.group, gi)
				ev.hour = append(ev.hour, int8(svcday.LocalHour(a.a)))
				if keep {
					ti, ok := tripIdx[st.tripID]
					if !ok {
						ti = int32(len(ev.trips))
						tripIdx[st.tripID] = ti
						ev.trips = append(ev.trips, st.tripID)
					}
					ev.trip = append(ev.trip, ti)
					ev.seq = append(ev.seq, int32(seq))
					ev.pos = append(ev.pos, int16(i/3))
					ev.tot = append(ev.tot, int16(len(st.stops)/3))
				}
			}
		}
	}
	return &built{ev: ev, obs: obs, tripRoute: tripRoute, sched: sched, arrivals: arrivals, nArr: nArr, blank: blank, offsetSnaps: offsetSnaps, routeIdx: routeIdx}, nil
}
