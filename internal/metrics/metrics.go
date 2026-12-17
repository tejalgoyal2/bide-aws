// Package metrics writes CloudWatch metrics as Embedded Metric Format log
// lines: the Lambda prints one JSON line and CloudWatch turns it into metrics,
// with no API call, no agent and no extra request to pay for.
//
// With no namespace set (staging, local runs) the line is plain structured
// log: the always-free tier allows 10 custom metrics, and they go to prod.
package metrics

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"
)

// Metric is one value and its CloudWatch unit ("Seconds", "Count", "None").
type Metric struct {
	Name  string
	Unit  string
	Value float64
}

// Emitter writes metric lines.
type Emitter struct {
	Namespace string // empty: log only
	Out       io.Writer
}

// FromEnv reads the namespace from METRICS_NAMESPACE.
func FromEnv() *Emitter { return &Emitter{Namespace: os.Getenv("METRICS_NAMESPACE"), Out: os.Stdout} }

// Emit writes one line holding every metric, plus any extra properties.
func (e *Emitter) Emit(props map[string]any, ms ...Metric) {
	line := map[string]any{}
	for k, v := range props {
		line[k] = v
	}
	defs := make([]map[string]string, 0, len(ms))
	for _, m := range ms {
		line[m.Name] = m.Value
		defs = append(defs, map[string]string{"Name": m.Name, "Unit": m.Unit})
	}
	if e.Namespace != "" && len(ms) > 0 {
		line["_aws"] = map[string]any{
			"Timestamp": time.Now().UnixMilli(),
			"CloudWatchMetrics": []map[string]any{{
				"Namespace":  e.Namespace,
				"Dimensions": [][]string{{}},
				"Metrics":    defs,
			}},
		}
	}
	b, err := json.Marshal(line)
	if err != nil {
		fmt.Fprintln(e.Out, `{"error":"metrics: unencodable line"}`)
		return
	}
	fmt.Fprintln(e.Out, string(b))
}
