// Command ingest is the recorder Lambda. EventBridge Scheduler invokes it once
// a minute; it polls vehicles six times, ten seconds apart, and trip updates
// once, and stores every new snapshot in DynamoDB.
//
// Invoked with {"once": true} it polls each feed once and returns: the staging
// smoke test uses that, since staging has no schedule.
package main

import (
	"context"
	"log"
	"time"

	"github.com/aws/aws-lambda-go/lambda"

	"github.com/tejalgoyal2/bide-aws/internal/awsenv"
	"github.com/tejalgoyal2/bide-aws/internal/feed"
	"github.com/tejalgoyal2/bide-aws/internal/ingest"
	"github.com/tejalgoyal2/bide-aws/internal/metrics"
)

type request struct {
	Once bool `json:"once"`
}

func main() {
	st, err := awsenv.Store(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	// Built once per container, so Last (the newest timestamp written per feed)
	// carries over between warm invocations.
	p := &ingest.Poller{Feeds: feed.NewClient(6 * time.Second), Sink: st, Metrics: metrics.FromEnv(), Now: time.Now, Sleep: ingest.SleepCtx}
	lambda.Start(func(ctx context.Context, req request) (ingest.Result, error) {
		// Stop with a few seconds in hand so a slow poll never hits the timeout.
		if dl, ok := ctx.Deadline(); ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithDeadline(ctx, dl.Add(-4*time.Second))
			defer cancel()
		}
		polls := 6
		if req.Once {
			polls = 1
		}
		return p.Run(ctx, polls, 10*time.Second)
	})
}
