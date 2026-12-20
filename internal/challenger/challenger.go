// Package challenger holds bide-ml's gradient-boosted model, embedded in the
// binary, and what it needs to be run: the training dates, and the route list
// that gives each route its category code.
package challenger

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"

	"github.com/tejalgoyal2/bide-aws/internal/gbt"
)

//go:embed model.json.gz
var embedded []byte

// Model is a loaded challenger.
type Model struct {
	ID      string   // first 12 hex digits of the sha256 of the model file
	Trained []string // the service days it was trained on
	GBT     *gbt.Model
	routes  map[string]int
}

// Embedded loads the model compiled into the binary.
func Embedded() (*Model, error) { return Load(embedded) }

// Load reads a gzipped model file: LightGBM dump_model() JSON with a "bide_ml"
// object holding the sorted training routes ("routes") and "trained" days.
func Load(gz []byte) (*Model, error) {
	z, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(z)
	if err != nil {
		return nil, err
	}
	var meta struct {
		BideML struct {
			Routes  []string `json:"routes"`
			Trained []string `json:"trained"`
		} `json:"bide_ml"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, err
	}
	if len(meta.BideML.Routes) == 0 {
		return nil, fmt.Errorf("challenger: model has no bide_ml.routes")
	}
	g, err := gbt.Load(raw)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(gz)
	m := &Model{ID: hex.EncodeToString(sum[:])[:12], Trained: meta.BideML.Trained, GBT: g, routes: map[string]int{}}
	for i, r := range meta.BideML.Routes {
		m.routes[r] = i
	}
	return m, nil
}

// RouteCode is the category the model was trained with for a route, or NaN for
// a route it has not seen (LightGBM's missing value).
func (m *Model) RouteCode(route string) float64 {
	if c, ok := m.routes[route]; ok {
		return float64(c)
	}
	return math.NaN()
}
