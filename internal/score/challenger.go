package score

import (
	"fmt"
	"math"

	"github.com/tejalgoyal2/bide-aws/internal/challenger"
	"github.com/tejalgoyal2/bide-aws/internal/jsnum"
	"github.com/tejalgoyal2/bide-aws/internal/model"
)

// Option changes what Day computes beyond bide's own scoreboard.
type Option func(*options)

type options struct{ ch *challenger.Model }

// WithChallenger also scores bide-ml's challenger on the same events. Without
// it Day's output is exactly bide's.
func WithChallenger(m *challenger.Model) Option { return func(o *options) { o.ch = m } }

// ChallengerBand is mean absolute error (seconds) for one band of events:
// the challenger beside bide+ and BC Transit's official prediction.
type ChallengerBand struct {
	Lo            int      `json:"lo"`           // minutes
	Hi            *int     `json:"hi,omitempty"` // minutes; absent for the open last lead band
	N             int      `json:"n"`
	Challenger    float64  `json:"challenger"`
	BidePlus      float64  `json:"bidePlus"`
	Official      float64  `json:"official"`
	VsOfficialPct *float64 `json:"vsOfficialPct,omitempty"`
	VsBidePlusPct *float64 `json:"vsBidePlusPct,omitempty"`
}

// ChallengerSummary is the shadow predictor's day. Buckets slice by how far
// ahead of the observed arrival the prediction was made (as the scoreboard's
// buckets do); LeadBands slice by the lead the predictor could see (official
// prediction minus made, which is how bide+ picks its weights).
type ChallengerSummary struct {
	Model         string           `json:"model"`
	Trained       []string         `json:"trained"`
	Overall       *Stats           `json:"overall"`
	VsOfficialPct float64          `json:"vsOfficialPct"`
	VsBidePlusPct float64          `json:"vsBidePlusPct"`
	Buckets       []ChallengerBand `json:"buckets"`
	LeadBands     []ChallengerBand `json:"leadBands"`
}

type acc struct {
	n             int
	ch, plus, off float64
}

func (a *acc) add(ch, plus, off float64) {
	a.n++
	a.ch += math.Abs(ch)
	a.plus += math.Abs(plus)
	a.off += math.Abs(off)
}

func pct(base, x float64) float64 { return jsnum.ToFixed(100*(base-x)/base, 1) }

func (a *acc) band(lo int, hi *int) ChallengerBand {
	n := float64(a.n)
	b := ChallengerBand{Lo: lo, Hi: hi, N: a.n, Challenger: jsnum.Round1(a.ch / n), BidePlus: jsnum.Round1(a.plus / n), Official: jsnum.Round1(a.off / n)}
	if a.n > 0 && a.off > 0 && a.plus > 0 {
		o, p := pct(a.off, a.ch), pct(a.plus, a.ch)
		b.VsOfficialPct, b.VsBidePlusPct = &o, &p
	}
	return b
}

// scoreChallenger runs the model over every event, with the features the
// export writes (the same featureRows code), and scores it against bide+ and
// official on those same events. errs is scratch space of capacity len(ev.A).
func scoreChallenger(b *built, date string, ch *challenger.Model, params model.Params, errs []float64) (*ChallengerSummary, error) {
	names := ch.GBT.Features
	const (
		srcCol = iota
		srcRouteCode
		srcBideLead
	)
	kind := make([]int, len(names))
	col := make([]int, len(names))
	for j, name := range names {
		switch name {
		case "route_code":
			kind[j] = srcRouteCode
		case "bide_lead":
			kind[j] = srcBideLead
		default:
			kind[j] = srcCol
			if col[j] = featureCol(name); col[j] < 0 {
				return nil, fmt.Errorf("challenger: model feature %q is not an export column", name)
			}
		}
	}
	colMade, colBide := featureCol("made"), featureCol("bide")
	ev := &b.ev
	x := make([]float64, len(names))
	var overall acc
	buckAcc := make([]acc, len(buckets))
	bandAcc := make([]acc, len(model.LeadBands))
	errs = errs[:0]
	err := b.featureRows(date, params, func(r *featRow) error {
		i := r.i
		for j := range x {
			switch kind[j] {
			case srcRouteCode:
				x[j] = ch.RouteCode(r.route)
			case srcBideLead:
				x[j] = r.v[colBide] - r.v[colMade]
			default:
				x[j] = r.v[col[j]]
			}
			// The model was trained on float32 columns.
			x[j] = float64(float32(x[j]))
		}
		made, off := ev.made(i), ev.off(i)
		pred := ev.official[i] + off + ch.GBT.Predict(x)
		ce := pred - ev.A[i]
		pe := ev.bidePlus(i, params) - ev.A[i]
		oe := ev.official[i] - ev.A[i]
		errs = append(errs, ce)
		overall.add(ce, pe, oe)
		h := ev.h(i)
		for k, bk := range buckets {
			if h > float64(bk[0]*60) && h <= float64(bk[1]*60) {
				buckAcc[k].add(ce, pe, oe)
			}
		}
		bandAcc[model.Band(math.Max(0, ev.official[i]+off-made))].add(ce, pe, oe)
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := &ChallengerSummary{Model: ch.ID, Trained: ch.Trained}
	if overall.n == 0 {
		return out, nil
	}
	out.Overall = stats(errs)
	out.VsOfficialPct = pct(overall.off, overall.ch)
	out.VsBidePlusPct = pct(overall.plus, overall.ch)
	for k, bk := range buckets {
		hi := bk[1]
		out.Buckets = append(out.Buckets, buckAcc[k].band(bk[0], &hi))
	}
	lo := 0
	for k, edge := range model.LeadBands {
		var hi *int
		if !math.IsInf(edge, 1) {
			h := int(edge / 60)
			hi = &h
		}
		out.LeadBands = append(out.LeadBands, bandAcc[k].band(lo, hi))
		lo = int(edge / 60)
	}
	return out, nil
}
