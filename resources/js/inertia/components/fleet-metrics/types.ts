import type { TrafficRow } from '@/components/analytics/trafficTable.svelte';
import type { FleetChartData } from './TrendCharts.svelte';

export type UsageCellData = { text: string; textClass: string; barClass: string; width: number };
export type ServerRow = TrafficRow & {
    uuid: string; name: string; url: string; online: boolean; reporting: boolean;
    cpu: UsageCellData; memory: UsageCellData; disk: UsageCellData; load: string; network: string; containers: number | string;
};
export type ContainerRow = TrafficRow & {
    name: string; image: string | null; link: string | null; server: string;
    cells: { key: string; pct: number; text: string }[];
};

/** Web\Fleet\MetricsController::state(). */
export type MetricsState = {
    range: string;
    serverUuid: string;
    containerMetric: string;
    hasServers: boolean;
    serverOptions: { value: string; label: string }[];
    enableLabel: string | null;
    kpis: {
        serversOnline: number; serversTotal: number; serversReporting: number; needsAttention: number; cpuApproximate: boolean;
        cpu: string; memory: string; disk: string; network: string; containers: string;
    };
    hottest: { name: string; value: string } | null;
    serverRows: ServerRow[];
    topContainers: ContainerRow[];
    chartData: FleetChartData;
};
