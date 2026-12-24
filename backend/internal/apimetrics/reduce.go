package apimetrics

// Point is a time in milliseconds and a value.
type Point = point

// Reduce averages a long window for each minute and keeps at most 1000 points, as HasMetrics::mapRows() does.
func Reduce(points []Point, minutes int) []Point { return reduce(points, minutes) }
