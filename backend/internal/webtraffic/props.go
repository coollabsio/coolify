package webtraffic

import (
	"cmp"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apimetrics"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

func round(value float64, places int) float64 {
	return math.Round(value*math.Pow10(places)) / math.Pow10(places)
}

func number(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }

func thousands(value int64) string { return phpvalue.NumberFormat(float64(value), 0) }

func share(part, total int64, places int) float64 {
	if total <= 0 {
		return 0
	}
	return round(float64(part)/float64(total)*100, places)
}

func latency(ms float64) string {
	switch {
	case ms >= 60_000:
		return phpvalue.NumberFormat(ms/60_000, 1) + " min"
	case ms >= 1000:
		return phpvalue.NumberFormat(ms/1000, 1) + " s"
	}
	return phpvalue.NumberFormat(ms, 1) + " ms"
}

// bar is the texts of a row and the width of its bar.
func bar(requests, bytes, highest int64) inertia.Props {
	return inertia.P("requestsText", phpvalue.CompactNumber(requests), "requestsTitle", thousands(requests)+" requests",
		"bytesText", phpvalue.FormatBytes(float64(bytes)), "width", min(100, round(float64(requests)/float64(max(1, highest))*100, 1)))
}

// list gives a row for each item, with the bar of its volume.
func list[T any](items []T, of func(T) (requests, bytes int64), row func(T) inertia.Props) []inertia.Props {
	highest, out := int64(1), []inertia.Props{}
	for _, item := range items {
		requests, _ := of(item)
		highest = max(highest, requests)
	}
	for _, item := range items {
		requests, bytes := of(item)
		out = append(out, append(row(item), bar(requests, bytes, highest)...))
	}
	return out
}

// spark is one value of each bucket of the series.
func spark[T any](report apimetrics.Report, value func(i int) T) []T {
	out := make([]T, len(report.Series))
	for i := range out {
		out[i] = value(i)
	}
	return out
}

func props(c *webauth.Context, report apimetrics.Report, mode, span string, apps, hosts []*volume) inertia.Props {
	total, series := report.Overview, report.Series
	countries, cities := countryRows(report), cityRows(report)
	labels, devices := deviceChart(report)
	hasRequests, hasDevices := false, slices.ContainsFunc(devices, func(n int64) bool { return n > 0 })
	for _, bucket := range series {
		hasRequests = hasRequests || bucket.Requests > 0
	}
	requests := spark(report, func(i int) int64 { return series[i].Requests })
	buckets := spark(report, func(i int) int64 { return series[i].Bucket })
	chart := inertia.P("range", span,
		"timeSeries", inertia.P("categories", buckets, "requests", requests,
			"s2xx", spark(report, func(i int) int64 { return series[i].S2 }), "s3xx", spark(report, func(i int) int64 { return series[i].S3 }),
			"s4xx", spark(report, func(i int) int64 { return series[i].S4 }), "s5xx", spark(report, func(i int) int64 { return series[i].S5 })),
		"requestsSpark", requests, "sparkCategories", buckets,
		"errorsSpark", spark(report, func(i int) int64 { return series[i].S4 + series[i].S5 }),
		"bandwidthSpark", spark(report, func(i int) int64 { return series[i].BytesIn + series[i].BytesOut }),
		"uniquesSpark", spark(report, func(i int) int64 { return series[i].Visitors }),
		"latencySpark", spark(report, func(i int) float64 { return round(series[i].P95, 1) }),
		"geo", markers(countries, cities), "deviceLabels", labels, "deviceSeries", devices)
	return inertia.P(
		"overview", inertia.P("requests", phpvalue.CompactNumber(total.Requests), "requestsTitle", thousands(total.Requests)+" requests",
			"uniques", phpvalue.CompactNumber(total.Visitors), "uniquesTitle", thousands(total.Visitors)+" unique visitors",
			"bandwidth", phpvalue.FormatBytes(float64(total.BytesIn+total.BytesOut)), "errorRate", number(share(total.Status.S4+total.Status.S5, total.Requests, 2))+"%",
			"latency", latency(total.Latency.P95)),
		"latencyApproximate", *report.LatencyApproximate, "uniquesApproximate", *report.UniquesApproximate, "chart", chart, "hasRequestSeries", hasRequests,
		"statusCodes", statusCodes(total.Status.S2, total.Status.S3, total.Status.S4, total.Status.S5),
		"topHosts", list(hosts, (*volume).size, func(v *volume) inertia.Props {
			return inertia.P("key", hash(v.key), "host", v.key, "pinned", v.key == "", "sort", inertia.P("name", v.key, "requests", v.requests, "bytesOut", v.bytes))
		}),
		"topApps", list(apps, (*volume).size, func(v *volume) inertia.Props {
			name, domain, link, service := v.key, any(nil), any(nil), false
			if v.owner != nil {
				name, domain, link, service = v.owner.name, orNil(v.owner.primary()), v.owner.link, v.owner.service
			}
			return inertia.P("key", v.key, "name", name, "domain", domain, "link", link, "isService", service,
				"sort", inertia.P("name", name, "requests", v.requests, "bytesOut", v.bytes))
		}),
		"topPaths", pathRows(report), "geo", geo(countries, cities, report.Attribution), "hasDeviceData", hasDevices, "breakdowns", breakdowns(report, mode))
}

func (v *volume) size() (int64, int64) { return v.requests, v.bytes }

func statusCodes(counts ...int64) inertia.Props {
	total, codes := int64(0), []inertia.Props{}
	for _, count := range counts {
		total += count
	}
	for i, look := range [][2]string{{"2xx", "#3b82f6"}, {"3xx", "#eab308"}, {"4xx", "#ec4899"}, {"5xx", "#a855f7"}} {
		codes = append(codes, inertia.P("label", look[0], "count", counts[i], "text", phpvalue.CompactNumber(counts[i]), "number", thousands(counts[i]),
			"color", look[1], "width", share(counts[i], total, 3), "pct", number(share(counts[i], total, 1))+"%"))
	}
	return inertia.P("total", total, "codes", codes)
}

const others = "__other__"

func pathRows(report apimetrics.Report) []inertia.Props {
	highest, out := int64(1), []inertia.Props{}
	for _, path := range report.TopPaths {
		highest = max(highest, path.Requests)
	}
	for _, path := range report.TopPaths {
		domain, href, other := "", any(nil), path.Path == others
		if path.Domain != nil {
			domain = *path.Domain
		}
		if domain != "" && !other {
			href = "https://" + domain + path.Path
		}
		rate := share(path.S4+path.S5, path.Requests, 1)
		out = append(out, append(inertia.P("key", hash(domain+"\n"+path.Path), "path", path.Path, "domain", orNil(domain), "isOther", other, "pinned", other, "href", href,
			"s4xx", path.S4, "s4xxText", phpvalue.CompactNumber(path.S4), "s4xxTitle", thousands(path.S4)+" client-error responses",
			"s5xx", path.S5, "s5xxText", phpvalue.CompactNumber(path.S5), "s5xxTitle", thousands(path.S5)+" server-error responses",
			"errorRate", rate, "errorRateText", number(rate)+"%", "p95Text", latency(path.P95), "p95Title", "p95 latency: "+phpvalue.NumberFormat(path.P95, 1)+" ms",
			"sort", inertia.P("name", path.Path+" "+domain, "requests", path.Requests, "s4xx", path.S4, "s5xx", path.S5, "errorRate", rate, "bytesOut", path.BytesOut, "p95", path.P95)),
			bar(path.Requests, path.BytesOut, highest)...))
	}
	return out
}

// place is a row of a country or a city.
type place struct {
	value, country, label, name, detail string
	requests, bytes                     int64
	lat, lon                            *float64
}

func (p place) size() (int64, int64) { return p.requests, p.bytes }

func byRequests(a, b place) int { return cmp.Compare(b.requests, a.requests) }

var countryCode = regexp.MustCompile(`\A[A-Z]{2}\n?\z`)

func countryName(code string) string {
	return cmp.Or(countries[strings.ToUpper(phpvalue.Trim(code))], "Unknown")
}

func countryRows(report apimetrics.Report) (out []place) {
	for _, row := range report.Breakdowns["country"] {
		if row.Requests > 0 {
			out = append(out, place{value: strings.ToUpper(row.Value), requests: row.Requests, bytes: row.BytesOut})
		}
	}
	return out
}

var region = regexp.MustCompile(`\A[A-Z]{2,3}\z`)

// cityRows is trafficCityRows(). A value is CC|subdivision|City.
func cityRows(report apimetrics.Report) []place {
	var out []place
	byKey, hasCity := map[string]int{}, false
	other := place{value: others, label: "Other", name: "Other"}
	for _, row := range report.Breakdowns["city"] {
		if row.Requests <= 0 {
			continue
		}
		parts := strings.SplitN(row.Value, "|", 3)
		if parts[0] = strings.ToUpper(parts[0]); len(parts) < 3 || !countryCode.MatchString(parts[0]) {
			other.requests += row.Requests
			other.bytes += row.BytesOut
			continue
		}
		p := place{value: row.Value, country: phpvalue.Trim(parts[0])}
		part, city := phpvalue.Trim(parts[1]), phpvalue.Trim(parts[2])
		if city == "" {
			p.label, p.name, p.detail = "Unknown, "+p.country, "Unknown", countryName(p.country)
		} else {
			hasCity = true
			if part += ", "; !region.MatchString(strings.TrimSuffix(part, ", ")) {
				part = ""
			}
			p.label, p.name, p.detail, p.lat, p.lon = city+", "+part+p.country, city, part+countryName(p.country), row.Lat, row.Lon
		}
		i, known := byKey[p.value]
		if !known {
			i = len(out)
			byKey[p.value], out = i, append(out, p)
		}
		out[i].requests += row.Requests
		out[i].bytes += row.BytesOut
	}
	if !hasCity {
		return nil
	}
	slices.SortStableFunc(out, byRequests)
	if other.requests > 0 {
		out = append(out, other)
	}
	return out
}

// markers is trafficGeoMarkers().
func markers(countryList, cities []place) inertia.Props {
	flat, points := []inertia.Props{}, []inertia.Props{}
	for _, country := range countryList {
		if countryCode.MatchString(country.value) {
			flat = append(flat, inertia.P("code", country.value, "requests", country.requests))
		}
	}
	for _, city := range cities {
		if city.lat != nil && city.lon != nil {
			points = append(points, inertia.P("lat", *city.lat, "lon", *city.lon, "requests", city.requests))
		}
	}
	return inertia.P("countries", flat, "cities", points)
}

func flag(code, size string) any {
	code = strings.ToLower(phpvalue.Trim(code))
	if !countryCode.MatchString(strings.ToUpper(code)) {
		return nil
	}
	return "https://flagcdn.com/" + size + "/" + code + ".png"
}

func geo(rows, cities []place, attribution *string) inertia.Props {
	var known []place
	unknown := place{}
	for _, row := range rows {
		if countryCode.MatchString(row.value) && countryName(row.value) != "Unknown" {
			known = append(known, row)
			continue
		}
		unknown.requests += row.requests
		unknown.bytes += row.bytes
	}
	shown := slices.Clone(known)
	if unknown.requests > 0 {
		shown = append(shown, unknown)
	}
	slices.SortStableFunc(shown, byRequests)
	return inertia.P("countries", list(shown, place.size, func(p place) inertia.Props {
		name := "Unknown"
		if p.value != "" {
			name = countryName(p.value)
		}
		return inertia.P("key", cmp.Or(p.value, "unknown"), "code", p.value, "name", name, "flag", flag(p.value, "24x18"), "flag2x", flag(p.value, "48x36"))
	}), "cities", list(cities, place.size, func(p place) inertia.Props {
		return inertia.P("key", hash(p.value), "name", p.name, "detail", p.detail, "label", p.label, "lat", p.lat, "lon", p.lon,
			"flag", flag(p.country, "24x18"), "flag2x", flag(p.country, "48x36"))
	}), "markers", markers(known, cities), "attribution", attribution)
}

func deviceLabel(device string) string {
	value := strings.ToLower(phpvalue.Trim(device))
	if label, ok := map[string]string{"": "Unknown", "pc": "Desktop", "smartphone": "Mobile", "mobilephone": "Mobile", "appliance": "Appliance", "crawler": "Bot"}[value]; ok {
		return label
	}
	return apiwrite.Title(value)
}

func deviceChart(report apimetrics.Report) (labels []string, series []int64) {
	totals := map[string]int64{}
	labels, series = []string{}, []int64{}
	for _, row := range report.Breakdowns["device"] {
		label := "Other"
		if row.Value != others {
			label = deviceLabel(row.Value)
		}
		if _, known := totals[label]; !known {
			labels = append(labels, label)
		}
		totals[label] += row.Requests
	}
	slices.SortStableFunc(labels, func(a, b string) int { return cmp.Compare(totals[b], totals[a]) })
	for _, label := range labels {
		series = append(series, totals[label])
	}
	return labels, series
}

var (
	containerTool = regexp.MustCompile(`(?i)\A(docker|docker-client|buildkit|containerd|podman|skopeo|cri-o)/`)
	sections      = []struct{ dimension, label, helper string }{
		{"protocol", "Top HTTP versions", "Request volume by negotiated HTTP protocol version."},
		{"cache", "Top cache statuses", "Reverse-proxy cache outcome (hit, miss, bypass, …) by request count."},
		{"status", "Top status codes", "Most frequent HTTP response status codes for the selected range."},
		{"referer", "Referrers", ""},
		{"browser", "Browsers", ""},
		{"os", "Operating systems", ""},
		{"agent", "AI agents & bots", "Bot and AI-crawler traffic (GPTBot, ClaudeBot, Googlebot, …) by request count."},
		{"ip", "Top IPs", "Busiest client IPs (real visitor IP, resolved behind Cloudflare / reverse proxies)."},
		{"useragent", "Top user agents", "Most frequent raw User-Agent strings for the selected range."},
	}
)

func breakdowns(report apimetrics.Report, mode string) []inertia.Props {
	out := []inertia.Props{}
	for _, section := range sections {
		if section.dimension == "ip" {
			if mode == "off" {
				continue
			}
			if mode == "anonymized" {
				section.label, section.helper = "Top networks", "Busiest client networks. IPs are anonymized to /24 (IPv4) and /48 (IPv6)."
			}
		}
		helper := cmp.Or(section.helper, fmt.Sprintf("Top %s by request count for the selected range.", strings.ToLower(section.label)))
		rows, highest := []inertia.Props{}, int64(1)
		for _, row := range report.Breakdowns[section.dimension] {
			highest = max(highest, row.Requests)
		}
		for _, row := range report.Breakdowns[section.dimension] {
			display, host, icon := cmp.Or(row.Value, "Unknown"), "", any(nil)
			switch {
			case row.Value == others:
				display = "Other"
			case section.dimension == "referer":
				host = apimetrics.RefererHost(row.Value)
				display = cmp.Or(host, "Direct / none")
			case section.dimension == "status" && row.Value == "0":
				display = "No response status (0)"
			}
			if host != "" {
				icon = "https://icons.duckduckgo.com/ip3/" + strings.ReplaceAll(url.QueryEscape(host), "+", "%20") + ".ico"
			}
			rows = append(rows, append(inertia.P("key", hash(row.Value), "display", display, "host", orNil(host), "favicon", icon, "pinned", row.Value == others,
				"hidable", section.dimension == "useragent" && containerTool.MatchString(phpvalue.Trim(row.Value)),
				"sort", inertia.P("name", display, "requests", row.Requests, "bytesOut", row.BytesOut)), bar(row.Requests, row.BytesOut, highest)...))
		}
		out = append(out, inertia.P("dimension", section.dimension, "label", section.label, "helper", helper, "rows", rows))
	}
	return out
}

// Summary is the answer of DashboardController::traffic().
func Summary(span string, servers int, captures []apimetrics.Capture) inertia.Props {
	report := apimetrics.Format(span, true, captures)
	overview := any(nil)
	if total := report.Overview; total != nil {
		overview = inertia.P("requests", total.Requests, "requestsCompact", phpvalue.CompactNumber(total.Requests), "requestsTitle", thousands(total.Requests)+" requests",
			"uniqueVisitors", phpvalue.CompactNumber(total.Visitors), "uniqueVisitorsTitle", thousands(total.Visitors)+" unique visitors",
			"bandwidth", phpvalue.FormatBytes(float64(total.BytesIn+total.BytesOut)), "errorRate", share(total.Status.S4+total.Status.S5, total.Requests, 2))
	}
	series := report.Series
	return inertia.P("range", span, "serverCount", servers, "overview", overview, "uniquesApproximate", len(captures) > 1,
		"sparkCategories", spark(report, func(i int) int64 { return series[i].Bucket }), "requestsSpark", spark(report, func(i int) int64 { return series[i].Requests }),
		"uniquesSpark", spark(report, func(i int) int64 { return series[i].Visitors }),
		"bandwidthSpark", spark(report, func(i int) int64 { return series[i].BytesIn + series[i].BytesOut }),
		"errorsSpark", spark(report, func(i int) int64 { return series[i].S4 + series[i].S5 }))
}
