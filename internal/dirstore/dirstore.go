// Package dirstore keeps snapshots as files (data/<feed>/<ts>.gz), for local
// recording and for checking the Go scorer against bide's JavaScript one.
package dirstore

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/tejalgoyal2/bide-aws/internal/store"
)

// Dir is a directory of snapshots.
type Dir string

// PutSnapshot writes one snapshot; the same timestamp overwrites the same file.
func (d Dir) PutSnapshot(_ context.Context, f store.Feed, ts int64, z []byte) error {
	dir := filepath.Join(string(d), string(f))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, strconv.FormatInt(ts, 10)+".gz"), z, 0o644)
}

// Snapshots returns a feed's snapshots with from <= ts < to, in time order.
func (d Dir) Snapshots(f store.Feed, from, to int64) ([]store.Snapshot, error) {
	ents, err := os.ReadDir(filepath.Join(string(d), string(f)))
	if err != nil {
		return nil, err
	}
	var out []store.Snapshot
	for _, e := range ents {
		ts, err := strconv.ParseInt(strings.TrimSuffix(e.Name(), ".gz"), 10, 64)
		if err != nil || ts < from || ts >= to {
			continue
		}
		z, err := os.ReadFile(filepath.Join(string(d), string(f), e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, store.Snapshot{TS: ts, Z: z})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out, nil
}
