// Package svcday maps between unix times and bide's service days. A service day
// runs from 3 am local time in Victoria to 24 hours later, so late-night trips
// stay with the day they started on.
package svcday

import (
	"time"
	_ "time/tzdata" // Lambda's minimal runtime has no zoneinfo; embed it
)

// Zone is Victoria's time zone.
var Zone = mustZone("America/Vancouver")

func mustZone(name string) *time.Location {
	l, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return l
}

// offsetMs is how far local wall-clock time is ahead of UTC at instant t (ms).
func offsetMs(t int64) int64 {
	_, off := time.UnixMilli(t).In(Zone).Zone()
	return int64(off) * 1000
}

// LocalTime is the unix time of hour:00 local on date (YYYY-MM-DD), worked out
// the way bide's scorer does it, so both agree on the day's edges.
func LocalTime(date string, hour int) int64 {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		panic(err)
	}
	wall := time.Date(d.Year(), d.Month(), d.Day(), hour, 0, 0, 0, time.UTC).UnixMilli()
	t := wall
	t -= offsetMs(t)
	t = wall - offsetMs(t)
	return t / 1000
}

// Window is a service day's [from, to) in unix seconds: 3 am local, plus 24 h.
func Window(date string) (from, to int64) {
	from = LocalTime(date, 3)
	return from, from + 86400
}

// Of is the service day an instant belongs to: its local date, or the day
// before when it falls before that date's 3 am. (Subtracting three hours from
// the instant would be wrong on the nights the clocks change.) Recorded
// snapshots are partitioned by it.
func Of(ts int64) string {
	d := time.Unix(ts, 0).In(Zone).Format("2006-01-02")
	if ts < LocalTime(d, 3) {
		p, _ := time.Parse("2006-01-02", d)
		d = p.AddDate(0, 0, -1).Format("2006-01-02")
	}
	return d
}

// Next is the date after date.
func Next(date string) string {
	d, _ := time.Parse("2006-01-02", date)
	return d.AddDate(0, 0, 1).Format("2006-01-02")
}

// Yesterday is yesterday's date in Victoria.
func Yesterday(now time.Time) string {
	return now.Add(-24 * time.Hour).In(Zone).Format("2006-01-02")
}

// LocalHour is the hour of day (0-23) in Victoria at unix time t, which may
// carry a fraction of a second.
func LocalHour(t float64) int {
	return time.UnixMilli(int64(t * 1000)).In(Zone).Hour()
}
