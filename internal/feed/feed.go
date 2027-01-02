// Package feed fetches BC Transit's GTFS-Realtime feeds for Victoria and
// decodes the fields bide uses, with the same meaning as bide's JavaScript
// decoder (shared/gtfsrt.js), so the nightly scores come out the same.
//
// bide's Worker hand-decodes protobuf to fit a 10 ms CPU budget. A Lambda has
// no such limit, so this uses the generated bindings from MobilityData instead:
// less code to trust, and the schema is the official one.
package feed

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/MobilityData/gtfs-realtime-bindings/golang/gtfs"
	"google.golang.org/protobuf/proto"
)

const (
	base     = "https://bct.tmix.se/gtfs-realtime/"
	operator = "?operatorIds=48" // Victoria
	// VehiclesURL and TripsURL are BC Transit's public open-data feeds.
	VehiclesURL = base + "vehicleupdates.pb" + operator
	TripsURL    = base + "tripupdates.pb" + operator
)

// Client fetches feeds with a timeout and an honest user agent.
type Client struct {
	HTTP      *http.Client
	UserAgent string
}

// NewClient returns a client whose requests give up after timeout.
//
// It speaks HTTP/1.1 on purpose. There a request that times out takes its
// connection with it, so the next poll dials a new one. Over HTTP/2 a timeout
// ends only the request: if the connection has gone dead it stays pooled, and
// every poll in this container fails until the kernel gives up on it about 15
// minutes later. Polls run one at a time, so HTTP/2 had nothing to offer.
func NewClient(timeout time.Duration) *Client {
	// Not a clone of http.DefaultTransport: that one already offers "h2" in its
	// TLS settings, and the server would take it up.
	t := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		TLSClientConfig:     &tls.Config{NextProtos: []string{"http/1.1"}},
		TLSHandshakeTimeout: timeout,
		IdleConnTimeout:     90 * time.Second,
		Protocols:           new(http.Protocols),
	}
	t.Protocols.SetHTTP1(true)
	return &Client{HTTP: &http.Client{Timeout: timeout, Transport: t}, UserAgent: "bide-aws (open-data recorder; github.com/tejalgoyal2/bide-aws)"}
}

// Get downloads one feed and returns its raw protobuf bytes.
func (c *Client) Get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("feed %s: HTTP %d", url, res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, 16<<20))
}

// Vehicle is one vehicle report. Absent fields keep the JavaScript decoder's
// defaults: Seq -1, Status 2 (IN_TRANSIT_TO), empty strings, zero times.
type Vehicle struct {
	ID        string
	TripID    string
	RouteID   string
	StartDate string
	Lat, Lon  float32
	Seq       int64
	Status    int32
	TS        int64
}

// Trip is one trip update. Stops is flat: seq, time, delay, seq, time, delay...
// time is the arrival time, or the departure time when no arrival time is given.
type Trip struct {
	TripID    string
	RouteID   string
	StartDate string
	Vehicle   string
	TS        int64
	Stops     []int64
}

func parse(raw []byte) (*gtfs.FeedMessage, error) {
	m := &gtfs.FeedMessage{}
	if err := proto.Unmarshal(raw, m); err != nil {
		return nil, fmt.Errorf("decode feed: %w", err)
	}
	return m, nil
}

// Timestamp is the feed header's timestamp: when BC Transit built it.
func Timestamp(raw []byte) (int64, error) {
	m, err := parse(raw)
	if err != nil {
		return 0, err
	}
	return int64(m.GetHeader().GetTimestamp()), nil
}

// DecodeVehicles returns the feed timestamp and every vehicle report.
func DecodeVehicles(raw []byte) (int64, []Vehicle, error) {
	m, err := parse(raw)
	if err != nil {
		return 0, nil, err
	}
	out := make([]Vehicle, 0, len(m.GetEntity()))
	for _, e := range m.GetEntity() {
		vp := e.GetVehicle()
		if vp == nil {
			continue
		}
		v := Vehicle{Seq: -1, Status: int32(vp.GetCurrentStatus())}
		if t := vp.GetTrip(); t != nil {
			v.TripID, v.RouteID, v.StartDate = t.GetTripId(), t.GetRouteId(), t.GetStartDate()
		}
		if p := vp.GetPosition(); p != nil {
			v.Lat, v.Lon = p.GetLatitude(), p.GetLongitude()
		}
		if vp.CurrentStopSequence != nil {
			v.Seq = int64(vp.GetCurrentStopSequence())
		}
		v.TS = int64(vp.GetTimestamp())
		v.ID = vp.GetVehicle().GetId()
		out = append(out, v)
	}
	return int64(m.GetHeader().GetTimestamp()), out, nil
}

// DecodeTrips returns the feed timestamp and every trip update. Skipped stops
// are left out, as bide does.
func DecodeTrips(raw []byte) (int64, []Trip, error) {
	m, err := parse(raw)
	if err != nil {
		return 0, nil, err
	}
	out := make([]Trip, 0, len(m.GetEntity()))
	for _, e := range m.GetEntity() {
		tu := e.GetTripUpdate()
		if tu == nil {
			continue
		}
		t := Trip{Vehicle: tu.GetVehicle().GetId(), TS: int64(tu.GetTimestamp())}
		if d := tu.GetTrip(); d != nil {
			t.TripID, t.RouteID, t.StartDate = d.GetTripId(), d.GetRouteId(), d.GetStartDate()
		}
		for _, s := range tu.GetStopTimeUpdate() {
			if s.GetScheduleRelationship() == gtfs.TripUpdate_StopTimeUpdate_SKIPPED {
				continue
			}
			seq := int64(-1)
			if s.StopSequence != nil {
				seq = int64(s.GetStopSequence())
			}
			// bide's decoder keeps one delay variable for both events, read in
			// wire order (arrival, then departure): departure's delay wins.
			var delay, arr, dep int64
			if a := s.GetArrival(); a != nil {
				if a.Delay != nil {
					delay = int64(a.GetDelay())
				}
				arr = a.GetTime()
			}
			if d := s.GetDeparture(); d != nil {
				if d.Delay != nil {
					delay = int64(d.GetDelay())
				}
				dep = d.GetTime()
			}
			tm := arr
			if tm == 0 {
				tm = dep
			}
			t.Stops = append(t.Stops, seq, tm, delay)
		}
		out = append(out, t)
	}
	return int64(m.GetHeader().GetTimestamp()), out, nil
}

// CompactTrips is bide's stored form of a trip-update snapshot: per trip,
// [tripId, routeId, startDate, vehicle, ts, deltas], with each stop's seq, time
// and delay delta-encoded against the previous stop so gzip squeezes it hard.
func CompactTrips(trips []Trip) ([]byte, error) {
	rows := make([][]any, 0, len(trips))
	for _, t := range trips {
		d := make([]int64, 0, len(t.Stops))
		var ps, pt, pd int64
		for i := 0; i+2 < len(t.Stops); i += 3 {
			d = append(d, t.Stops[i]-ps, t.Stops[i+1]-pt, t.Stops[i+2]-pd)
			ps, pt, pd = t.Stops[i], t.Stops[i+1], t.Stops[i+2]
		}
		rows = append(rows, []any{t.TripID, t.RouteID, t.StartDate, t.Vehicle, t.TS, d})
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rows); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// CompactTrip is one decoded row of a stored trip-update snapshot.
type CompactTrip struct {
	TripID    string
	RouteID   string
	StartDate string
	Deltas    []int64
}

// ParseCompact reads a stored trip-update snapshot back.
func ParseCompact(b []byte) ([]CompactTrip, error) {
	var rows [][]json.RawMessage
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, err
	}
	out := make([]CompactTrip, 0, len(rows))
	for _, r := range rows {
		if len(r) < 6 {
			return nil, fmt.Errorf("compact trip: %d fields", len(r))
		}
		var t CompactTrip
		_ = json.Unmarshal(r[0], &t.TripID)
		_ = json.Unmarshal(r[1], &t.RouteID)
		_ = json.Unmarshal(r[2], &t.StartDate)
		if err := json.Unmarshal(r[5], &t.Deltas); err != nil {
			return nil, fmt.Errorf("compact trip deltas: %w", err)
		}
		out = append(out, t)
	}
	return out, nil
}

// Gzip compresses b.
func Gzip(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	w, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if _, err := w.Write(b); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Gunzip decompresses b.
func Gunzip(b []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}
