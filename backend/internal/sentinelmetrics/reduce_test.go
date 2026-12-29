package sentinelmetrics

import "testing"

func TestLongRangeSampling(t *testing.T) {
	points := make([]Point, 2024)
	for i := range points {
		points[i] = Point{float64(i+1) * 1000, float64((i + 1) % 13)}
	}
	// Reference positions from PHP downsampleLTTB, including its inclusive last bucket.
	got := Reduce(points, 90)
	if len(got) != 1000 || got[0] != (Point{1000, 1}) || got[600] != (Point{1217000, 8}) || got[998] != (Point{2024000, 9}) || got[999] != got[998] {
		t.Fatal("unexpected chart downsampling")
	}
}
