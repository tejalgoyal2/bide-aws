// Command score is the nightly scoring Lambda. EventBridge Scheduler invokes
// it at 4 am Victoria time; it scores yesterday's service day (or the date in
// {"date": "YYYY-MM-DD"}) and stores the scoreboard summary.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/aws/aws-lambda-go/lambda"

	"github.com/tejalgoyal2/bide-aws/internal/awsenv"
	"github.com/tejalgoyal2/bide-aws/internal/challenger"
	"github.com/tejalgoyal2/bide-aws/internal/metrics"
	"github.com/tejalgoyal2/bide-aws/internal/model"
	"github.com/tejalgoyal2/bide-aws/internal/score"
	"github.com/tejalgoyal2/bide-aws/internal/store"
	"github.com/tejalgoyal2/bide-aws/internal/svcday"
)

// A whole day has 1.9 to 3.2 million events. Below this, buses were missing
// from the feed nearly all day, and settings fitted on what is left would carry
// into the next three days. bide's own scorer uses the same floor.
const minEvents = 200_000

type request struct {
	Date string `json:"date"`
}

type response struct {
	Date    string  `json:"date"`
	Events  int     `json:"events"`
	Seconds float64 `json:"seconds"`
}

func main() {
	st, err := awsenv.Store(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	// The shadow model is parsed once per container, not per invocation.
	ch, err := challenger.Embedded()
	if err != nil {
		log.Fatal(err)
	}
	m := metrics.FromEnv()
	lambda.Start(func(ctx context.Context, req request) (response, error) {
		start := time.Now()
		date := req.Date
		if date == "" {
			date = svcday.Yesterday(start)
		}
		if _, err := time.Parse("2006-01-02", date); err != nil {
			return response{}, fmt.Errorf("bad date %q", date)
		}
		params, err := previousParams(ctx, st, date)
		if err != nil {
			return response{}, err
		}
		from, to := svcday.Window(date)
		read := func(f store.Feed) ([]score.Snapshot, error) {
			snaps, err := st.Snapshots(ctx, f, date, from, to)
			if err != nil {
				return nil, err
			}
			return score.FromStore(snaps), nil
		}
		vp, err := read(store.Vehicles)
		if err != nil {
			return response{}, err
		}
		tu, err := read(store.Trips)
		if err != nil {
			return response{}, err
		}
		sum, err := score.Day(date, vp, tu, params, start, score.WithChallenger(ch))
		if err != nil && !errors.Is(err, score.ErrNoArrivals) {
			return response{}, err
		}
		if err == nil && sum == nil {
			return response{}, fmt.Errorf("nothing recorded for %s", date)
		}
		if err != nil || sum.Events < minEvents {
			// BC Transit's fault, not the scorer's: the no-buses alarm covers it.
			// It still counts as a run, and nothing is stored.
			n := 0
			if sum != nil {
				n = sum.Events
			}
			m.Emit(map[string]any{"date": date, "vehicleSnapshots": len(vp), "tripSnapshots": len(tu), "skipped": "too few events"},
				metrics.Metric{Name: "EventsScored", Unit: "Count", Value: float64(n)})
			return response{Date: date, Events: n, Seconds: time.Since(start).Seconds()}, nil
		}
		if err := st.PutDay(ctx, date, sum); err != nil {
			return response{}, err
		}
		secs := time.Since(start).Seconds()
		ms := []metrics.Metric{
			{Name: "ScoreSeconds", Unit: "Seconds", Value: secs},
			{Name: "EventsScored", Unit: "Count", Value: float64(sum.Events)},
		}
		if sum.Overall.Official != nil {
			ms = append(ms,
				metrics.Metric{Name: "OfficialMAE", Unit: "Seconds", Value: sum.Overall.Official.MAE},
				metrics.Metric{Name: "BidePlusMAE", Unit: "Seconds", Value: sum.Overall.BidePlus.MAE})
		}
		if sum.Challenger != nil && sum.Challenger.Overall != nil {
			ms = append(ms, metrics.Metric{Name: "ChallengerMAE", Unit: "Seconds", Value: sum.Challenger.Overall.MAE})
		}
		m.Emit(map[string]any{"date": date, "vehicleSnapshots": len(vp), "tripSnapshots": len(tu)}, ms...)
		return response{Date: date, Events: sum.Events, Seconds: secs}, nil
	})
}

// previousParams are the settings learned on earlier scored days, as bide does.
func previousParams(ctx context.Context, st *store.Store, date string) (model.Params, error) {
	days, err := st.Days(ctx, date, 30)
	if err != nil {
		return model.Params{}, err
	}
	in := make([]model.Day, 0, len(days))
	for _, d := range days {
		b, _ := json.Marshal(d)
		var s struct {
			Date            string  `json:"date"`
			FeedClockOffset float64 `json:"feedClockOffset"`
			Params          struct {
				Fitted *model.Params `json:"fitted"`
			} `json:"params"`
		}
		if err := json.Unmarshal(b, &s); err != nil {
			return model.Params{}, err
		}
		in = append(in, model.Day{Date: s.Date, Fitted: s.Params.Fitted, FeedClockOffset: s.FeedClockOffset})
	}
	return model.BlendParams(in, model.Defaults()), nil
}
