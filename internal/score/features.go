package score

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tejalgoyal2/bide-aws/internal/model"
	"github.com/tejalgoyal2/bide-aws/internal/svcday"
)

// Features writes one scored day's events, one row each, as gzipped CSV for
// bide-ml: exactly the rows Day scores (same code builds them), with every
// baseline prediction and some extra features.
//
// LEAKAGE RULE. A row is a prediction made at time `made` (the feed timestamp
// of the trip-update snapshot). Every feature column may use only:
//   - vehicle reports whose `known` (the first vehicle snapshot carrying them)
//     is <= made;
//   - observed arrivals whose `known` <= made;
//   - the trip-update snapshot at `made` (its stop list and predictions);
//   - the timetable (scheduled times, which are fixed before the day starts);
//   - the calendar (made's hour, the service date's weekday).
//
// Columns marked TARGET-SIDE are not features: A (the observed arrival), h
// (A - made), hour (the hour of A) exist only to score and slice.
//
// params are the bide / bide+ settings the baselines use; pass the settings
// fitted on the previous day to keep bide+ honest.
func Features(date string, vp, tu []Snapshot, params model.Params, outPath string) (int, error) {
	if len(vp) == 0 || len(tu) == 0 {
		return 0, fmt.Errorf("no snapshots for %s", date)
	}
	b, err := build(date, vp, tu, true)
	if err != nil {
		return 0, err
	}
	f, err := os.Create(outPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	zw, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	w := bufio.NewWriterSize(zw, 1<<20)
	w.WriteString(strings.Join(featCols[:], ","))
	w.WriteByte('\n')
	buf := make([]byte, 0, 512)
	n := 0
	err = b.featureRows(date, params, func(r *featRow) error {
		n++
		buf = buf[:0]
		for c := range featCols {
			if c > 0 {
				buf = append(buf, ',')
			}
			switch c {
			case colServiceDate:
				buf = append(buf, date...)
			case colRoute:
				buf = append(buf, r.route...)
			case colTrip:
				buf = append(buf, r.trip...)
			default:
				if x := r.v[c]; !math.IsNaN(x) {
					buf = strconv.AppendFloat(buf, x, 'f', -1, 64)
				}
			}
		}
		buf = append(buf, '\n')
		_, err := w.Write(buf)
		return err
	})
	if err != nil {
		return 0, err
	}
	if err := w.Flush(); err != nil {
		return 0, err
	}
	if err := zw.Close(); err != nil {
		return 0, err
	}
	return n, f.Close()
}

// featCols are the export's columns, in order.
var featCols = [...]string{
	"service_date", "made", "A", "official", "sched", "off", "h", "hour", "route", "trip", "seq",
	"official_lead", "official_delay", "bide", "bideplus",
	"has", "prevA", "prevSched", "nextSched",
	// features beyond the scorer's own
	"hour_made", "dow", "stops_before", "stops_total", "sched_lead", "official_minus_bide",
	"arr_stale", "arr_delay",
	"rep_n", "rep_stale", "rep_seqgap", "rep_status", "rep_delay",
	"route_delay_mean10", "route_n10", "route_last_delay", "route_last_age",
	"stop_delay_mean30", "stop_n30", "stop_last_delay", "stop_last_age",
}

const (
	colServiceDate = 0
	colRoute       = 8
	colTrip        = 9
)

// featureCol is the index of a numeric export column in featRow.v, or -1.
func featureCol(name string) int {
	for i, c := range featCols {
		if c == name && i != colServiceDate && i != colRoute && i != colTrip {
			return i
		}
	}
	return -1
}

// featRow is one event's export row. v holds every numeric column by its
// featCols index (NaN for a missing value); the three text columns are not in v.
type featRow struct {
	i           int
	route, trip string
	v           [len(featCols)]float64
}

// featureRows calls fn for every event, in event order, with its features.
// The export and the challenger both read events through it, so training and
// serving features are the same code.
func (b *built) featureRows(date string, params model.Params, fn func(*featRow) error) error {
	ev := &b.ev
	n := len(ev.A)
	// Arrivals indexed for "what had other buses just done" queries. Each is
	// usable only from its `known` onward.
	type arr struct {
		known int64
		delay float64
		trip  int32
	}
	tripID := map[string]int32{}
	intern := func(s string) int32 {
		if i, ok := tripID[s]; ok {
			return i
		}
		i := int32(len(tripID))
		tripID[s] = i
		return i
	}
	byRoute := map[string][]arr{}
	byStop := map[string][]arr{} // route + stop sequence
	tripNames := make([]string, 0, len(b.arrivals))
	for t := range b.arrivals {
		tripNames = append(tripNames, t)
	}
	sort.Strings(tripNames)
	for _, t := range tripNames {
		route := b.tripRoute[t]
		ti := intern(t)
		// Ties on `known` are ordered by stop sequence, so the order (and
		// route_last_delay) does not depend on map iteration.
		seqs := make([]int64, 0, len(b.arrivals[t]))
		for seq := range b.arrivals[t] {
			seqs = append(seqs, seq)
		}
		sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
		for _, seq := range seqs {
			a := b.arrivals[t][seq]
			sc, ok := b.sched[t][seq]
			if !ok {
				continue
			}
			x := arr{known: a.known, delay: a.a - float64(sc), trip: ti}
			byRoute[route] = append(byRoute[route], x)
			k := route + "|" + strconv.FormatInt(seq, 10)
			byStop[k] = append(byStop[k], x)
		}
	}
	for _, m := range []map[string][]arr{byRoute, byStop} {
		for _, l := range m {
			sort.SliceStable(l, func(i, j int) bool {
				if l[i].known != l[j].known {
					return l[i].known < l[j].known
				}
				return l[i].trip < l[j].trip
			})
		}
	}
	// recent: mean delay of arrivals known in (made-window, made], excluding
	// this trip's own; n; the newest one's delay and age.
	recent := func(l []arr, made float64, window float64, own int32) (mean float64, cnt int, last, age float64) {
		hi := sort.Search(len(l), func(i int) bool { return float64(l[i].known) > made })
		lo := sort.Search(len(l), func(i int) bool { return float64(l[i].known) > made-window })
		var sum float64
		last, age = math.NaN(), math.NaN()
		for i := lo; i < hi; i++ {
			if l[i].trip == own {
				continue
			}
			sum += l[i].delay
			cnt++
			last, age = l[i].delay, made-float64(l[i].known)
		}
		if cnt == 0 {
			return math.NaN(), 0, last, age
		}
		return sum / float64(cnt), cnt, last, age
	}

	dow := 0
	if d, err := time.Parse("2006-01-02", date); err == nil {
		dow = int(d.Weekday())
	}
	var row featRow

	// Group-level work is done once per group (rows of a group are contiguous
	// within one snapshot's trip).
	curGroup := int32(-1)
	var (
		gOwn                    int32
		rN                      int
		rStale, rStatus, rDelay float64
		rmMean, rmLast, rmAge   float64
		rmN                     int
		arrStale, arrDelay      float64
		routeName               string
	)
	for i := 0; i < n; i++ {
		g := ev.g(i)
		made := g.made
		tripName := ev.trips[ev.trip[i]]
		if ev.group[i] != curGroup {
			curGroup = ev.group[i]
			routeName = ev.routes[g.route]
			gOwn = intern(tripName)
			// Latest vehicle report this trip had known by `made`.
			rN, rStale, rStatus, rDelay = 0, math.NaN(), math.NaN(), math.NaN()
			list := b.obs[tripName]
			for j := len(list) - 1; j >= 0; j-- {
				if float64(list[j].known) <= made {
					rN = j + 1
					r := list[j]
					rStale = made - float64(r.t)
					rStatus = float64(r.status)
					if sc, ok := b.sched[tripName][r.seq]; ok {
						rDelay = float64(r.t) - float64(sc)
					}
					break
				}
			}
			rmMean, rmN, rmLast, rmAge = recent(byRoute[routeName], made, 600, gOwn)
			arrStale, arrDelay = math.NaN(), math.NaN()
			if g.has {
				arrStale = made - g.prevA
				arrDelay = g.prevA - g.prevSched
			}
		}
		seq := int64(ev.seq[i])
		// Seq gap between the target stop and the vehicle's latest known report.
		gap := math.NaN()
		if rN > 0 {
			list := b.obs[tripName]
			gap = float64(seq - list[rN-1].seq)
		}
		smean, sn, slast, sage := recent(byStop[routeName+"|"+strconv.FormatInt(seq, 10)], made, 1800, gOwn)

		official := ev.official[i]
		off := g.off
		bide := ev.bide(i, params)
		plus := ev.bidePlus(i, params)
		row.i = i
		row.route, row.trip = routeName, tripName
		v := row.v[:]
		k := 0
		put := func(x float64) { v[k] = x; k++ }
		put(math.NaN()) // service_date
		put(made)
		put(ev.A[i])
		put(official)
		put(ev.sched[i])
		put(off)
		put(ev.h(i))
		put(float64(ev.hour[i]))
		put(math.NaN()) // route
		put(math.NaN()) // trip
		put(float64(seq))
		put(official + off - made)
		put(official - ev.sched[i])
		put(bide)
		put(plus)
		hasF := 0.0
		if g.has {
			hasF = 1
		}
		put(hasF)
		put(g.prevA)
		put(g.prevSched)
		put(g.nextSched)
		put(float64(svcday.LocalHour(made)))
		put(float64(dow))
		put(float64(ev.pos[i]))
		put(float64(ev.tot[i]))
		put(ev.sched[i] + off - made)
		put(official + off - bide)
		put(arrStale)
		put(arrDelay)
		put(float64(rN))
		put(rStale)
		put(gap)
		put(rStatus)
		put(rDelay)
		put(rmMean)
		put(float64(rmN))
		put(rmLast)
		put(rmAge)
		put(smean)
		put(float64(sn))
		put(slast)
		put(sage)
		if err := fn(&row); err != nil {
			return err
		}
	}
	return nil
}
