// Package gbt evaluates a LightGBM model from its dump_model() JSON, with no
// dependencies. It supports what bide-ml's regression models use: numerical
// "<=" splits and categorical "==" splits, with LightGBM's missing-value rules,
// summed over trees (no averaging, identity output).
package gbt

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Model is a loaded forest.
type Model struct {
	Features []string
	trees    []node
}

// node is one tree node; leaf nodes have left == right == nil.
type node struct {
	feature     int
	threshold   float64
	categorical bool
	cats        map[int]bool
	missing     string // "None", "Zero" or "NaN"
	defaultLeft bool
	left, right *node
	leaf        float64
}

type jnode struct {
	SplitFeature *int            `json:"split_feature"`
	Threshold    json.RawMessage `json:"threshold"`
	DecisionType string          `json:"decision_type"`
	DefaultLeft  bool            `json:"default_left"`
	MissingType  string          `json:"missing_type"`
	Left         *jnode          `json:"left_child"`
	Right        *jnode          `json:"right_child"`
	LeafValue    float64         `json:"leaf_value"`
}

type jmodel struct {
	Objective    string   `json:"objective"`
	AverageOut   bool     `json:"average_output"`
	NumClass     int      `json:"num_class"`
	PerIteration int      `json:"num_tree_per_iteration"`
	FeatureNames []string `json:"feature_names"`
	TreeInfo     []struct {
		Structure *jnode `json:"tree_structure"`
	} `json:"tree_info"`
}

// Load reads dump_model() JSON.
func Load(b []byte) (*Model, error) {
	var jm jmodel
	if err := json.Unmarshal(b, &jm); err != nil {
		return nil, err
	}
	if jm.AverageOut || jm.NumClass > 1 || jm.PerIteration > 1 {
		return nil, fmt.Errorf("gbt: only single-output, summed models are supported")
	}
	if !strings.HasPrefix(jm.Objective, "regression") {
		return nil, fmt.Errorf("gbt: objective %q unsupported", jm.Objective)
	}
	m := &Model{Features: jm.FeatureNames}
	for i, t := range jm.TreeInfo {
		n, err := convert(t.Structure)
		if err != nil {
			return nil, fmt.Errorf("gbt: tree %d: %w", i, err)
		}
		m.trees = append(m.trees, *n)
	}
	return m, nil
}

func convert(j *jnode) (*node, error) {
	if j.SplitFeature == nil {
		return &node{leaf: j.LeafValue}, nil
	}
	n := &node{feature: *j.SplitFeature, missing: j.MissingType, defaultLeft: j.DefaultLeft}
	switch j.DecisionType {
	case "<=":
		if err := json.Unmarshal(j.Threshold, &n.threshold); err != nil {
			return nil, err
		}
	case "==":
		var s string
		if err := json.Unmarshal(j.Threshold, &s); err != nil {
			return nil, err
		}
		n.categorical = true
		n.cats = map[int]bool{}
		for _, p := range strings.Split(s, "||") {
			v, err := strconv.Atoi(p)
			if err != nil {
				return nil, err
			}
			n.cats[v] = true
		}
	default:
		return nil, fmt.Errorf("decision type %q unsupported", j.DecisionType)
	}
	var err error
	if n.left, err = convert(j.Left); err != nil {
		return nil, err
	}
	if n.right, err = convert(j.Right); err != nil {
		return nil, err
	}
	return n, nil
}

// NumTrees is the number of trees.
func (m *Model) NumTrees() int { return len(m.trees) }

// Predict is the model's output for one row; NaN marks a missing value.
func (m *Model) Predict(x []float64) float64 {
	var s float64
	for i := range m.trees {
		s += m.trees[i].eval(x)
	}
	return s
}

const zeroThreshold = 1e-35

func (n *node) eval(x []float64) float64 {
	for n.left != nil {
		v := x[n.feature]
		var left bool
		if n.categorical {
			// LightGBM: negative or (NaN with missing type NaN) goes right;
			// other NaN counts as category 0.
			switch {
			case math.IsNaN(v):
				left = n.missing != "NaN" && n.cats[0]
			case int(v) < 0:
				left = false
			default:
				left = n.cats[int(v)]
			}
		} else {
			if math.IsNaN(v) && n.missing != "NaN" {
				v = 0
			}
			if (n.missing == "Zero" && v >= -zeroThreshold && v <= zeroThreshold) || (n.missing == "NaN" && math.IsNaN(v)) {
				left = n.defaultLeft
			} else {
				left = v <= n.threshold
			}
		}
		if left {
			n = n.left
		} else {
			n = n.right
		}
	}
	return n.leaf
}
