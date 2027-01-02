package sentinelreport

import "app/internal/apiwrite"

// ParseSummary is SentinelMetricsClient::parseSummary().
func ParseSummary(body *apiwrite.Map) (*apiwrite.Map, error) { return parseSummary(body) }
