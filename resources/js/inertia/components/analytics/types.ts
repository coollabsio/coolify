/** The props of the traffic analytics data (App\Support\TrafficAnalyticsProps). */
import type { TrafficRow } from './trafficTable.svelte';

export type Volume = { requestsText: string; requestsTitle: string; bytesText: string; width: number };
export type HostRow = TrafficRow & Volume & { host: string };
export type AppRow = TrafficRow & Volume & { name: string; domain: string | null; link: string | null; isService: boolean };
export type PathRow = TrafficRow & Volume & {
    path: string; domain: string | null; isOther: boolean; href: string | null;
    s4xx: number; s4xxText: string; s4xxTitle: string; s5xx: number; s5xxText: string; s5xxTitle: string;
    errorRate: number; errorRateText: string; p95Text: string; p95Title: string;
};
export type BreakdownRow = TrafficRow & Volume & { display: string; host: string | null; favicon: string | null };
export type Breakdown = { dimension: string; label: string; helper: string; rows: BreakdownRow[] };
export type CountryRow = Volume & { key: string; code: string; name: string; flag: string | null; flag2x: string | null };
export type CityRow = Volume & { key: string; name: string; detail: string; label: string; lat: number | null; lon: number | null; flag: string | null; flag2x: string | null };
export type GeoMarkers = { countries: { code: string; requests: number }[]; cities: { lat: number; lon: number; requests: number }[] };

export type ChartPayload = {
    range: string;
    timeSeries: { categories: number[]; requests: number[] };
    requestsSpark: number[];
    sparkCategories: number[];
    errorsSpark: number[];
    bandwidthSpark: number[];
    uniquesSpark: number[];
    latencySpark: number[];
    geo: GeoMarkers;
    deviceLabels: string[];
    deviceSeries: number[];
};

export type AnalyticsData = {
    overview: { requests: string; requestsTitle: string; uniques: string; uniquesTitle: string; bandwidth: string; errorRate: string; latency: string };
    latencyApproximate: boolean;
    uniquesApproximate: boolean;
    chart: ChartPayload;
    hasRequestSeries: boolean;
    statusCodes: { total: number; codes: { label: string; count: number; text: string; number: string; color: string; width: number; pct: string }[] };
    topHosts: HostRow[];
    topApps: AppRow[];
    topPaths: PathRow[];
    geo: { countries: CountryRow[]; cities: CityRow[]; markers: GeoMarkers; attribution: string | null };
    hasDeviceData: boolean;
    breakdowns: Breakdown[];
};

/** Web\Fleet\AnalyticsController::state(). */
export type AnalyticsState = {
    chartId: string;
    range: string;
    serverUuid: string;
    appUuid: string;
    hasServers: boolean;
    serverOptions: { value: string; label: string }[];
    appOptions: { value: string; label: string; header?: boolean }[];
    nudge: { key: string; count: number; name: string | null; url: string } | null;
    serverIndexUrl: string;
    data: AnalyticsData | null;
};

/** The time ranges of the analytics and the fleet metrics. */
export const rangeOptions = [
    { value: '24h', label: 'Last 24 hours' },
    { value: '7d', label: 'Last 7 days' },
    { value: '30d', label: 'Last 30 days' },
];
