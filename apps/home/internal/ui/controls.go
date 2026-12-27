package ui

import (
	"math"
	"techo5.dev/home/internal/home"
)

func brightnessBounds(e home.Endpoint) (float64, float64) {
	if e.LevelRange.Max <= 0 {
		return 0, 100
	}
	return math.Ceil(e.LevelRange.Min * 100 / e.LevelRange.Max), 100
}
func brightnessPercent(e home.Endpoint) *float64 {
	if e.Level == nil || e.LevelRange.Max <= 0 {
		return nil
	}
	min, max := brightnessBounds(e)
	v := math.Round(*e.Level * 100 / e.LevelRange.Max)
	v = math.Max(min, math.Min(max, v))
	return &v
}
func kelvinBounds(e home.Endpoint) (float64, float64) {
	if e.MiredRange.Min <= 0 || e.MiredRange.Max <= 0 {
		return 0, 0
	}
	min, max := math.Ceil(1e6/e.MiredRange.Max), math.Floor(1e6/e.MiredRange.Min)
	gridMin, gridMax := math.Ceil(min/100)*100, math.Floor(max/100)*100
	if gridMin <= gridMax {
		return gridMin, gridMax
	}
	return min, max
}
func colorKelvin(e home.Endpoint) *float64 {
	if e.Mireds == nil || *e.Mireds <= 0 {
		return nil
	}
	min, max := kelvinBounds(e)
	v := math.Max(min, math.Min(max, math.Round((1e6 / *e.Mireds)/100)*100))
	return &v
}
