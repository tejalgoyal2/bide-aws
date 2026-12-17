// Package model is bide's two arrival-prediction models, ported from bide's
// shared/model.js. Times are unix seconds, already corrected for any
// whole-hour error in the feed's clock.
package model

import (
	"math"

	"github.com/tejalgoyal2/bide-aws/internal/jsnum"
)

// Params are a day's model settings: bide's delay decay (Rho when late, Gamma
// when early), its drift Beta in seconds per timetable minute, bide+'s fallback
// drift C, and bide+'s blend weights W per lead band (nil where a band had too
// little data). From says which earlier days they were learned on.
type Params struct {
	Rho   float64     `json:"rho"`
	Gamma float64     `json:"gamma"`
	Beta  float64     `json:"beta"`
	C     *float64    `json:"c,omitempty"`
	W     [][]float64 `json:"w,omitempty"`
	From  string      `json:"from,omitempty"`
}

// Defaults are the settings used before any day has been scored.
func Defaults() Params {
	c := 0.0
	return Params{Rho: 0.95, Gamma: 0.5, Beta: 0, C: &c}
}

// sane: any "delay" beyond two hours is a data fault (another day's run of the
// same trip id, a stuck clock), not a late bus, and is ignored.
const sane = 7200

// BideAt is bide v1: delay persistence with drift. The bus's delay is the one
// seen at the last stop it reached (prevA against its timetable ps), or more
// if it still hasn't reached its next stop (timetable nextS). The delay decays
// with timetable distance ahead, plus a drift. has is false when the bus hasn't
// been seen to reach any stop yet.
func BideAt(made, s float64, has bool, prevA, ps, nextS float64, p Params) float64 {
	live := math.Inf(-1)
	if nextS != 0 {
		live = made - nextS
	}
	if math.Abs(live) > sane {
		live = math.Inf(-1)
	}
	if !has || math.Abs(prevA-ps) > sane {
		return math.Max(s+math.Max(0, live), made+15)
	}
	d := math.Max(prevA-ps, live)
	ahead := math.Max(0, s-ps)
	base := p.Gamma
	if d >= 0 {
		base = p.Rho
	}
	k := math.Pow(base, ahead/600)
	return math.Max(math.Max(s+float64(d*k)+(p.Beta*ahead)/60, prevA+float64(0.75*ahead)), made+15)
}

// LeadBands are the upper edges, in seconds, of BC Transit's lead time bands.
var LeadBands = []float64{120, 300, 600, 900, 1200, math.Inf(1)}

// Band is the index of the lead band holding lead.
func Band(lead float64) int {
	for i, b := range LeadBands {
		if lead <= b {
			return i
		}
	}
	return -1
}

// Features are bide+'s inputs, each in seconds from now.
func Features(made, official, bide, s float64) []float64 {
	return []float64{1, math.Max(0, official-made), math.Max(0, bide-made), s - made}
}

// PlusAt is bide+: a blend of BC Transit's prediction, bide's and the
// timetable, with weights per lead band learned on earlier days. Days fitted
// before the blend existed carry only C, a drift per lead minute.
func PlusAt(made, official, bide, s float64, p Params) float64 {
	lead := math.Max(0, official-made)
	b := Band(lead)
	var w []float64
	if p.W != nil && b >= 0 && b < len(p.W) {
		w = p.W[b]
	}
	if w == nil {
		c := 0.0
		if p.C != nil {
			c = *p.C
		}
		return math.Max(official+(c*lead)/60, made+15)
	}
	x := Features(made, official, bide, s)
	v := made + float64(w[0]*x[0])
	v += float64(w[1] * x[1])
	v += float64(w[2] * x[2])
	v += float64(w[3] * x[3])
	return math.Max(v, made+15)
}

// Day is what BlendParams needs from an earlier scored day.
type Day struct {
	Date            string
	Fitted          *Params
	FeedClockOffset float64
}

// BlendParams are a day's settings: those learned on up to three earlier
// normal days (days when the feed's clock was right), averaged, so one odd day
// can't swing the next. days are newest first.
func BlendParams(days []Day, defaults Params) Params {
	var ok []Day
	for _, d := range days {
		if d.Fitted != nil && !(d.FeedClockOffset > 0.2) {
			ok = append(ok, d)
			if len(ok) == 3 {
				break
			}
		}
	}
	if len(ok) == 0 {
		out := defaults
		out.From = "defaults"
		return out
	}
	mean := func(f func(Params) float64) float64 {
		s := 0.0
		for _, d := range ok {
			s += f(*d.Fitted)
		}
		return jsnum.ToFixed(s/float64(len(ok)), 4)
	}
	c := mean(func(p Params) float64 {
		if p.C == nil {
			return 0
		}
		return *p.C
	})
	out := Params{
		Rho:   mean(func(p Params) float64 { return p.Rho }),
		Gamma: mean(func(p Params) float64 { return p.Gamma }),
		Beta:  mean(func(p Params) float64 { return p.Beta }),
		C:     &c,
	}
	var withW []Params
	for _, d := range ok {
		if d.Fitted.W != nil {
			withW = append(withW, *d.Fitted)
		}
	}
	if len(withW) > 0 {
		out.W = make([][]float64, len(LeadBands))
		for b := range LeadBands {
			var ws [][]float64
			for _, p := range withW {
				if b < len(p.W) && p.W[b] != nil {
					ws = append(ws, p.W[b])
				}
			}
			if len(ws) == 0 {
				continue
			}
			row := make([]float64, len(ws[0]))
			for j := range row {
				s := 0.0
				for _, w := range ws {
					s += w[j]
				}
				row[j] = jsnum.ToFixed(s/float64(len(ws)), 4)
			}
			out.W[b] = row
		}
	}
	from := ""
	for i, d := range ok {
		if i > 0 {
			from += ", "
		}
		from += d.Date
	}
	out.From = from
	return out
}
