// Command bidectl is bide-aws's local tool:
//
//	bidectl record -dir data                     record the live feeds to files
//	bidectl score  -dir data -date D [-params J] [-model M]
//	                                             score a day from files, print JSON
//	bidectl features -dir data -date D [-params J] -out F.csv.gz
//	                                             export scored events with features (bide-ml)
//	bidectl serve  -dir data -addr :8787         serve files the way bide's Worker
//	                                             exports them, for the JS scorer
//	bidectl export -table T -date D -dir data    copy a day from DynamoDB to files
package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/tejalgoyal2/bide-aws/internal/challenger"
	"github.com/tejalgoyal2/bide-aws/internal/dirstore"
	"github.com/tejalgoyal2/bide-aws/internal/feed"
	"github.com/tejalgoyal2/bide-aws/internal/ingest"
	"github.com/tejalgoyal2/bide-aws/internal/metrics"
	"github.com/tejalgoyal2/bide-aws/internal/model"
	"github.com/tejalgoyal2/bide-aws/internal/score"
	"github.com/tejalgoyal2/bide-aws/internal/store"
	"github.com/tejalgoyal2/bide-aws/internal/svcday"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: bidectl record|score|features|serve|export [flags]")
	}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	dir := fs.String("dir", "data", "snapshot directory")
	date := fs.String("date", "", "service day, YYYY-MM-DD")
	params := fs.String("params", "", "model settings as JSON (default: bide's defaults)")
	addr := fs.String("addr", "127.0.0.1:8787", "listen address")
	modelFlag := fs.String("model", "embedded", `score: challenger model: "embedded" (the one in the binary, as the Lambda uses), "none", or a .json.gz path`)
	out := fs.String("out", "", "features: output file (gzipped CSV)")
	table := fs.String("table", "", "DynamoDB table")
	_ = fs.Parse(args)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var err error
	switch cmd {
	case "record":
		err = record(ctx, dirstore.Dir(*dir))
	case "score":
		err = scoreDir(dirstore.Dir(*dir), *date, *params, *modelFlag)
	case "features":
		err = features(dirstore.Dir(*dir), *date, *params, *out)
	case "serve":
		err = serve(dirstore.Dir(*dir), *addr)
	case "export":
		err = export(ctx, *table, *date, dirstore.Dir(*dir))
	default:
		err = fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func record(ctx context.Context, d dirstore.Dir) error {
	p := &ingest.Poller{Feeds: feed.NewClient(8 * time.Second), Sink: d, Metrics: &metrics.Emitter{Out: os.Stderr}, Now: time.Now, Sleep: ingest.SleepCtx}
	for ctx.Err() == nil {
		next := time.Now().Truncate(time.Minute).Add(time.Minute)
		if _, err := p.Run(ctx, 6, 10*time.Second); err != nil {
			log.Print(err)
		}
		_ = ingest.SleepCtx(ctx, time.Until(next))
	}
	return nil
}

func loadParams(s string) (model.Params, error) {
	if s == "" {
		return model.Defaults(), nil
	}
	var p model.Params
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		return p, err
	}
	p.From = "command line"
	return p, nil
}

func features(d dirstore.Dir, date, paramJSON, out string) error {
	if date == "" || out == "" {
		return fmt.Errorf("-date and -out are required")
	}
	p, err := loadParams(paramJSON)
	if err != nil {
		return err
	}
	vp, tu, err := loadDay(d, date)
	if err != nil {
		return err
	}
	n, err := score.Features(date, vp, tu, p, out)
	if err != nil {
		return err
	}
	log.Printf("%s: %d rows -> %s", date, n, out)
	return nil
}

func loadDay(d dirstore.Dir, date string) (vp, tu []score.Snapshot, err error) {
	from, to := svcday.Window(date)
	read := func(f store.Feed) ([]score.Snapshot, error) {
		snaps, err := d.Snapshots(f, from, to)
		if err != nil {
			return nil, err
		}
		return score.FromStore(snaps), nil
	}
	if vp, err = read(store.Vehicles); err != nil {
		return
	}
	tu, err = read(store.Trips)
	return
}

func loadModel(spec string) (*challenger.Model, error) {
	switch spec {
	case "none":
		return nil, nil
	case "embedded", "":
		return challenger.Embedded()
	}
	b, err := os.ReadFile(spec)
	if err != nil {
		return nil, err
	}
	return challenger.Load(b)
}

func scoreDir(d dirstore.Dir, date, paramJSON, modelSpec string) error {
	if date == "" {
		return fmt.Errorf("-date is required")
	}
	p, err := loadParams(paramJSON)
	if err != nil {
		return err
	}
	ch, err := loadModel(modelSpec)
	if err != nil {
		return err
	}
	vp, tu, err := loadDay(d, date)
	if err != nil {
		return err
	}
	var opts []score.Option
	if ch != nil {
		opts = append(opts, score.WithChallenger(ch))
	}
	sum, err := score.Day(date, vp, tu, p, time.Now(), opts...)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", " ")
	return enc.Encode(sum)
}

// serve answers /api/export and /api/scores the way bide's Worker does, from
// files, so bide's unmodified JavaScript scorer can score the same snapshots.
func serve(d dirstore.Dir, addr string) error {
	http.HandleFunc("/api/scores", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte("[]"))
	})
	http.HandleFunc("/api/export", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
		to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
		snaps, err := d.Snapshots(store.Feed(q.Get("table")), from, to)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if len(snaps) > 2000 { // the Worker pages 2,000 rows at a time
			snaps = snaps[:2000]
		}
		for _, s := range snaps {
			var h [8]byte
			binary.BigEndian.PutUint32(h[:4], uint32(s.TS))
			binary.BigEndian.PutUint32(h[4:], uint32(len(s.Z)))
			_, _ = w.Write(h[:])
			_, _ = w.Write(s.Z)
		}
	})
	log.Printf("serving %s on http://%s", d, addr)
	return http.ListenAndServe(addr, nil)
}

func export(ctx context.Context, table, date string, d dirstore.Dir) error {
	if table == "" || date == "" {
		return fmt.Errorf("-table and -date are required")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	st := &store.Store{DB: dynamodb.NewFromConfig(cfg), Table: table}
	from, to := svcday.Window(date)
	for _, f := range []store.Feed{store.Vehicles, store.Trips} {
		snaps, err := st.Snapshots(ctx, f, date, from, to)
		if err != nil {
			return err
		}
		for _, s := range snaps {
			if err := d.PutSnapshot(ctx, f, s.TS, s.Z); err != nil {
				return err
			}
		}
		log.Printf("%s: %d snapshots", f, len(snaps))
	}
	return nil
}
