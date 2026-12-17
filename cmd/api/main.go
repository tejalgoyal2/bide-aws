// Command api is bide-aws's read API, served from a Lambda function URL:
//
//	GET /api/scores   every scored service day, newest first (as bide's /api/scores)
//	GET /api/live     the newest vehicle snapshot, decoded
//	GET /api/health   how old the newest snapshot of each feed is
//
// A function URL rather than API Gateway: the API needs no auth, request
// mapping or usage plans, and a function URL costs nothing on top of Lambda.
package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"

	"github.com/tejalgoyal2/bide-aws/internal/awsenv"
	"github.com/tejalgoyal2/bide-aws/internal/feed"
	"github.com/tejalgoyal2/bide-aws/internal/store"
)

type api struct {
	st  *store.Store
	now func() time.Time

	// Scored days change once a night, and reading them all costs over a
	// hundred read units: cache them in the warm container for five minutes,
	// so public traffic can't eat the capacity the nightly scorer needs.
	mu       sync.Mutex
	scores   []map[string]any
	scoresAt time.Time
}

func (a *api) days(ctx context.Context) ([]map[string]any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.scores != nil && a.now().Sub(a.scoresAt) < 5*time.Minute {
		return a.scores, nil
	}
	days, err := a.st.Days(ctx, "", 400)
	if err != nil {
		return nil, err
	}
	a.scores, a.scoresAt = days, a.now()
	return days, nil
}

func main() {
	st, err := awsenv.Store(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	a := &api{st: st, now: time.Now}
	lambda.Start(a.handle)
}

func (a *api) handle(ctx context.Context, req events.LambdaFunctionURLRequest) (events.LambdaFunctionURLResponse, error) {
	if req.RequestContext.HTTP.Method != http.MethodGet {
		return reply(http.StatusMethodNotAllowed, map[string]string{"error": "GET only"}, 0), nil
	}
	switch req.RawPath {
	case "/api/scores":
		days, err := a.days(ctx)
		if err != nil {
			return fail(err), nil
		}
		return reply(http.StatusOK, days, 300), nil
	case "/api/live":
		s, err := a.st.Latest(ctx, store.Vehicles, a.now())
		if err != nil {
			return fail(err), nil
		}
		if s == nil {
			return reply(http.StatusNotFound, map[string]string{"error": "no snapshot yet"}, 0), nil
		}
		raw, err := feed.Gunzip(s.Z)
		if err != nil {
			return fail(err), nil
		}
		_, vs, err := feed.DecodeVehicles(raw)
		if err != nil {
			return fail(err), nil
		}
		type bus struct {
			ID     string  `json:"id"`
			Trip   string  `json:"trip"`
			Route  string  `json:"route"`
			Lat    float32 `json:"lat"`
			Lon    float32 `json:"lon"`
			Seq    int64   `json:"seq"`
			Status int32   `json:"status"`
			TS     int64   `json:"ts"`
		}
		out := make([]bus, len(vs))
		for i, v := range vs {
			out[i] = bus{v.ID, v.TripID, v.RouteID, v.Lat, v.Lon, v.Seq, v.Status, v.TS}
		}
		return reply(http.StatusOK, map[string]any{"ts": s.TS, "vehicles": out}, 5), nil
	case "/api/health":
		h := map[string]any{}
		healthy := true
		for _, f := range []store.Feed{store.Vehicles, store.Trips} {
			s, err := a.st.Latest(ctx, f, a.now())
			if err != nil {
				return fail(err), nil
			}
			if s == nil {
				h[string(f)] = nil
				healthy = false
				continue
			}
			age := a.now().Unix() - s.TS
			h[string(f)] = map[string]int64{"ts": s.TS, "ageSeconds": age}
			if age > 600 {
				healthy = false
			}
		}
		h["healthy"] = healthy
		code := http.StatusOK
		if !healthy {
			code = http.StatusServiceUnavailable
		}
		return reply(code, h, 0), nil
	}
	return reply(http.StatusNotFound, map[string]string{"error": "not found"}, 0), nil
}

func reply(code int, body any, maxAge int) events.LambdaFunctionURLResponse {
	b, err := json.Marshal(body)
	if err != nil {
		return fail(err)
	}
	return events.LambdaFunctionURLResponse{
		StatusCode: code,
		Headers: map[string]string{
			"content-type":  "application/json",
			"cache-control": "public, max-age=" + itoa(maxAge),
		},
		Body: string(b),
	}
}

func fail(err error) events.LambdaFunctionURLResponse {
	log.Printf("error: %v", err)
	return events.LambdaFunctionURLResponse{StatusCode: http.StatusInternalServerError, Headers: map[string]string{"content-type": "application/json"}, Body: `{"error":"internal"}`}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }
