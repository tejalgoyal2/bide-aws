// Package jsnum reproduces the few JavaScript number operations bide's scorer
// relies on, so the Go port rounds exactly as the original does.
//
// The scorer's results are checked against bide's JavaScript scorer on the
// same recorded data (see parity/). Two differences would otherwise show:
//   - Math.round rounds halves up (toward +Infinity); Go's math.Round rounds
//     them away from zero.
//   - Number.prototype.toFixed rounds an exact tie up in magnitude; Go's strconv
//     rounds it to even.
//
// The third trap is in the callers, not here: Go may fuse a*b+c into one FMA
// instruction on arm64 (Lambda's Graviton and Apple silicon), which rounds once
// where JavaScript rounds twice. Products that feed a sum are written as
// float64(a*b), which the Go spec guarantees is rounded on its own.
package jsnum

import (
	"math"
	"math/big"
	"strconv"
	"strings"
)

// Round is JavaScript's Math.round.
func Round(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	f := math.Floor(x)
	if x-f >= 0.5 {
		f++
	}
	return f + 0 // turns -0 into 0, as JSON.stringify prints it
}

// Round1 is Math.round(x * 10) / 10. The float64() matters: once Round is
// inlined, Go may otherwise fuse x*10 with Round's subtraction into one FMA,
// and 0.95 would round to 0.9 instead of JavaScript's 1.
func Round1(x float64) float64 { return Round(float64(x*10)) / 10 }

// ToFixed is +x.toFixed(d): x rounded to d decimals, ties away from zero,
// worked out on x's exact binary value as the ECMAScript spec requires.
func ToFixed(x float64, d int) float64 {
	neg := x < 0
	if neg {
		x = -x
	}
	exact := new(big.Float).SetFloat64(x).Text('f', 1100)
	intPart, frac, _ := strings.Cut(exact, ".")
	frac += strings.Repeat("0", d+1)
	keep, rest := frac[:d], frac[d:]
	digits := []byte(intPart + keep)
	if rest[0] >= '5' {
		i := len(digits) - 1
		for i >= 0 && digits[i] == '9' {
			digits[i] = '0'
			i--
		}
		if i < 0 {
			digits = append([]byte{'1'}, digits...)
		} else {
			digits[i]++
		}
	}
	s := string(digits)
	if d > 0 {
		s = s[:len(s)-d] + "." + s[len(s)-d:]
	}
	v, _ := strconv.ParseFloat(s, 64)
	if neg {
		v = -v
	}
	return v + 0
}
