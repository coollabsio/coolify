package sentinelmetrics

import (
	"math"
	"slices"
)

// pointAlias is a time in milliseconds and a value.
type pointAlias = Point

// reduceAlias averages a long window for each minute and keeps at most 1000 points, as HasMetrics::mapRows() does.
func reduceAlias(points []pointAlias, minutes int) []pointAlias { return Reduce(points, minutes) }

type Point [2]float64

func Reduce(points []Point, minutes int) []Point {
	if minutes > 1440 {
		type bucket struct{ sum, count float64 }
		buckets := map[int64]bucket{}
		times := make([]int64, 0)
		for _, p := range points {
			t := int64(p[0]) / 60000 * 60000
			b, exists := buckets[t]
			if !exists {
				times = append(times, t)
			}
			buckets[t] = bucket{b.sum + p[1], b.count + 1}
		}
		slices.Sort(times)
		points = points[:0]
		for _, t := range times {
			b := buckets[t]
			points = append(points, Point{float64(t), b.sum / b.count})
		}
	}
	const limit = 1000
	if minutes <= 60 || len(points) <= limit {
		return points
	}
	// Preserve the PHP downsampleLTTB inclusive bucket boundaries and tie order.
	result := make([]Point, 1, limit)
	result[0] = points[0]
	width := float64(len(points)-2) / (limit - 2)
	boundary := func(i int) int { return int(float64(i)*width) + 1 }
	last := len(points) - 1
	for i := 0; i < limit-2; i++ {
		start, end := boundary(i+1), min(boundary(i+2), last)
		var avg Point
		nextStart, nextEnd := boundary(i+2), min(boundary(i+3), last)
		if nextStart <= nextEnd {
			for _, p := range points[nextStart : nextEnd+1] {
				avg[0] += p[0]
				avg[1] += p[1]
			}
			count := float64(nextEnd - nextStart + 1)
			avg[0] /= count
			avg[1] /= count
		}
		prev := result[len(result)-1]
		largest := -1.0
		var selected Point
		for _, p := range points[start : end+1] {
			area := math.Abs((prev[0]-avg[0])*(p[1]-prev[1]) - (prev[0]-p[0])*(avg[1]-prev[1]))
			if area > largest {
				largest = area
				selected = p
			}
		}
		result = append(result, selected)
	}
	return append(result, points[last])
}
