package apimetrics

// Capture is one set of answers of Sentinel for a resource. Its JSON fields are overview, series, paths, breakdowns
// and attribution.
type Capture = trafficCapture

// Report is a ResourceTraffic object of the API.
type Report = trafficReport

// Format is ResourceTrafficReport::build() for answers that Sentinel gave already.
func Format(span string, sensitive bool, captures []Capture) Report {
	return formatTraffic(span, sensitive, captures)
}
