package sentineltraffic

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// Read only the fields used by ResourceTrafficReport. Visitor dimensions
// require an explicit grant even when a capture already contains them.
type counters struct {
	Requests int64 `json:"requests"`
	BytesIn  int64 `json:"bytes_in"`
	BytesOut int64 `json:"bytes_out"`
	Visitors int64 `json:"unique_visitors"`
}

type statuses struct {
	S2 int64 `json:"s2xx"`
	S3 int64 `json:"s3xx"`
	S4 int64 `json:"s4xx"`
	S5 int64 `json:"s5xx"`
}

func (c *counters) add(o counters) {
	c.Requests += o.Requests
	c.BytesIn += o.BytesIn
	c.BytesOut += o.BytesOut
	c.Visitors += o.Visitors
}

func (s *statuses) add(o statuses) {
	s.S2 += o.S2
	s.S3 += o.S3
	s.S4 += o.S4
	s.S5 += o.S5
}

type overview struct {
	counters
	Status  statuses `json:"status"`
	Latency struct {
		P50 float64 `json:"p50"`
		P95 float64 `json:"p95"`
		P99 float64 `json:"p99"`
	} `json:"latency"`
	ErrorRate float64 `json:"error_rate"`
}

// MarshalJSON keeps the order of the fields in PHP.
func (o overview) MarshalJSON() ([]byte, error) {
	return json.Marshal(apiwrite.M("requests", o.Requests, "unique_visitors", o.Visitors, "bytes_in", o.BytesIn, "bytes_out", o.BytesOut,
		"error_rate", o.ErrorRate, "latency", o.Latency, "status", o.Status))
}

type bucket struct {
	Bucket int64 `json:"bucket"`
	statuses
	counters
	P95 float64 `json:"p95"`
}

type path struct {
	Path     string  `json:"path"`
	Domain   *string `json:"domain"`
	Requests int64   `json:"requests"`
	BytesOut int64   `json:"bytes_out"`
	S4       int64   `json:"s4xx"`
	S5       int64   `json:"s5xx"`
	P95      float64 `json:"p95"`
}

type breakdown struct {
	Value    string   `json:"value"`
	Requests int64    `json:"requests"`
	BytesOut int64    `json:"bytes_out"`
	Lat      *float64 `json:"lat,omitempty"`
	Lon      *float64 `json:"lon,omitempty"`
}

type breakdowns map[string][]breakdown

// MarshalJSON keeps the order of the dimensions in PHP.
func (b breakdowns) MarshalJSON() ([]byte, error) {
	if b == nil {
		return []byte("null"), nil
	}
	out := apiwrite.M()
	for _, dimension := range dimensions {
		if rows, ok := b[dimension]; ok {
			out.Set(dimension, rows)
		}
	}
	return json.Marshal(out)
}

// One already-scoped Sentinel response set. Domain names and IP mode come
// from the authorized resource and its server, never the incoming JSON.
type trafficCapture struct {
	Overview overview
	Series   []bucket
	Paths    []struct {
		path
		App string
	}
	Breakdowns  map[string][]breakdown
	Attribution *string
	Domains     map[string]string `json:"-"`
	IPMode      string            `json:"-"`
}

type trafficReport struct {
	Enabled            bool       `json:"enabled"`
	Range              string     `json:"range"`
	Overview           *overview  `json:"overview"`
	LatencyApproximate *bool      `json:"latency_approximate"`
	UniquesApproximate *bool      `json:"uniques_approximate"`
	Series             []bucket   `json:"series"`
	TopPaths           []path     `json:"top_paths"`
	Breakdowns         breakdowns `json:"breakdowns"`
	Attribution        *string    `json:"attribution"`
}

func formatTraffic(span string, sensitive bool, sources []trafficCapture) trafficReport {
	report := trafficReport{Range: span}
	if sources == nil {
		return report
	}
	report.Enabled = true
	multi := len(sources) > 1
	report.LatencyApproximate = &multi
	report.UniquesApproximate = &multi
	report.Overview = &overview{}
	report.Series = []bucket{}
	report.TopPaths = []path{}
	report.Breakdowns = breakdowns{}
	byTime := map[int64]int{}
	byPath := map[[2]string]int{}
	for _, source := range sources {
		if report.Attribution == nil {
			report.Attribution = source.Attribution
		}
		o := report.Overview
		o.counters.add(source.Overview.counters)
		o.Status.add(source.Overview.Status)
		o.Latency.P50 = max(o.Latency.P50, source.Overview.Latency.P50)
		o.Latency.P95 = max(o.Latency.P95, source.Overview.Latency.P95)
		o.Latency.P99 = max(o.Latency.P99, source.Overview.Latency.P99)
		for _, row := range source.Series {
			i, found := byTime[row.Bucket]
			if !found {
				byTime[row.Bucket] = len(report.Series)
				report.Series = append(report.Series, row)
				continue
			}
			b := &report.Series[i]
			b.counters.add(row.counters)
			b.statuses.add(row.statuses)
			b.P95 = max(b.P95, row.P95)
		}
		for _, row := range source.Paths {
			if row.Path == "__other__" {
				row.App = ""
			}
			key := [2]string{row.App, row.Path}
			i, found := byPath[key]
			if !found {
				row.Domain = nil
				if domain, ok := source.Domains[row.App]; row.App != "" && ok {
					row.Domain = &domain
				}
				byPath[key] = len(report.TopPaths)
				report.TopPaths = append(report.TopPaths, row.path)
				continue
			}
			p := &report.TopPaths[i]
			p.Requests += row.Requests
			p.BytesOut += row.BytesOut
			p.S4 += row.S4
			p.S5 += row.S5
			p.P95 = max(p.P95, row.P95)
		}
	}
	if o := report.Overview; o.Requests > 0 {
		o.ErrorRate = phpvalue.Round(float64(o.Status.S4+o.Status.S5)/float64(o.Requests)*100, 2)
	}
	slices.SortFunc(report.Series, func(a, b bucket) int { return cmp.Compare(a.Bucket, b.Bucket) })
	slices.SortStableFunc(report.TopPaths, func(a, b path) int { return cmp.Compare(b.Requests, a.Requests) })
	report.TopPaths = report.TopPaths[:min(50, len(report.TopPaths))]
	for _, dim := range dimensions {
		if !sensitive && (dim == "ip" || dim == "useragent") {
			continue
		}
		if len(sources) > 0 && sources[0].IPMode == "off" && (dim == "ip" || dim == "city") {
			continue
		}
		report.Breakdowns[dim] = mergeBreakdown(dim, sources)
	}
	return report
}

func mergeBreakdown(dim string, sources []trafficCapture) []breakdown {
	rows := []breakdown{}
	byValue := map[string]int{}
	for _, source := range sources {
		if source.IPMode == "off" && (dim == "ip" || dim == "city") {
			continue
		}
		for _, row := range source.Breakdowns[dim] {
			if dim == "referer" {
				row.Value = cmp.Or(RefererHost(row.Value), row.Value)
			}
			if dim != "city" || row.Lat == nil || row.Lon == nil {
				row.Lat = nil
				row.Lon = nil
			}
			i, found := byValue[row.Value]
			if !found {
				byValue[row.Value] = len(rows)
				rows = append(rows, row)
				continue
			}
			rows[i].Requests += row.Requests
			rows[i].BytesOut += row.BytesOut
			if rows[i].Lat == nil {
				rows[i].Lat, rows[i].Lon = row.Lat, row.Lon
			}
		}
	}
	slices.SortStableFunc(rows, func(a, b breakdown) int { return cmp.Compare(b.Requests, a.Requests) })
	return rows[:min(50, len(rows))]
}

// RefererHost is refererHost(). It is empty for a value without a host.
func RefererHost(value string) string {
	value = phpvalue.Trim(value)
	if !strings.Contains(value, "://") {
		value = "http://" + value
	}
	parsed, ok := phpvalue.ParseURL(value)
	if !ok || parsed.Host == "0" {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(parsed.Host), "www.")
}

// Capture is one set of answers of Sentinel for a resource. Its JSON fields are overview, series, paths, breakdowns
// and attribution.
type Capture = trafficCapture

// Report is a ResourceTraffic object of the API.
type Report = trafficReport

// Format is ResourceTrafficReport::build() for answers that Sentinel gave already.
func Format(span string, sensitive bool, captures []Capture) Report {
	return formatTraffic(span, sensitive, captures)
}
