package gbt

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"math"
	"os"
	"testing"
)

func gunzipFile(t *testing.T, path string) []byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestMatchesLightGBM checks 1,000 rows of the 2026-12-19 test day against the
// predictions Python's LightGBM made with the same model (ml/train.py writes
// both fixtures).
func TestMatchesLightGBM(t *testing.T) {
	m, err := Load(gunzipFile(t, "../challenger/model.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		X    [][]*float64 `json:"X"`
		Pred []float64    `json:"pred"`
	}
	if err := json.Unmarshal(gunzipFile(t, "testdata/check.json.gz"), &fx); err != nil {
		t.Fatal(err)
	}
	if len(fx.X) != 1000 || len(fx.Pred) != 1000 {
		t.Fatalf("fixture has %d rows", len(fx.X))
	}
	worst := 0.0
	for i, row := range fx.X {
		x := make([]float64, len(row))
		for j, v := range row {
			if v == nil {
				x[j] = math.NaN()
			} else {
				x[j] = *v
			}
		}
		d := math.Abs(m.Predict(x) - fx.Pred[i])
		worst = math.Max(worst, d)
		if d > 1e-9 {
			t.Fatalf("row %d: go %v, python %v (diff %g)", i, m.Predict(x), fx.Pred[i], d)
		}
	}
	t.Logf("%d trees, 1000 rows, worst difference %g", m.NumTrees(), worst)
}
