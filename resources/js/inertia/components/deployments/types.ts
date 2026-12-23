import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

/** A row of App\Http\Controllers\Web\Resource\DeploymentController::historyRow(). */
export type DeploymentRow = {
    uuid: string;
    url: string;
    status: string;
    statusLabel: string;
    statusType: StatusBadgeType;
    sourceLabel: string;
    sourceKey: string;
    serverId: number | null;
    serverName: string;
    duration: string;
    commit: string | null;
    commitUrl: string | null;
    commitMessage: string | null;
    startedTitle: string;
    startedHuman: string;
    startedShort: string;
};

export type FilterOption = { value: string; label: string };

/** DeploymentController::historyPage(). */
export type HistoryPage = {
    rows: DeploymentRow[];
    total: number;
    skip: number;
    take: number;
    currentPage: number;
    lastPage: number;
    from: number;
    to: number;
};

/** DeploymentController::historyProps(): the first page and the filter options (Livewire Index mount()). */
export type HistoryProps = HistoryPage & {
    pullRequestId: string | null;
    options: {
        pullRequestOptions: FilterOption[];
        statusFilterOptions: FilterOption[];
        sourceFilterOptions: FilterOption[];
        serverFilterOptions: FilterOption[];
    };
};

export type DeploymentUrls = { index: string; history: string; deployment: string; vulnerabilities: string };

export type LogLine = { timestamp: string; text: string; command: boolean; hidden: boolean; stderr: boolean };

/** DeploymentController::deploymentState(). */
export type DeploymentState = {
    uuid: string;
    url: string;
    status: string;
    statusLabel: string;
    statusType: StatusBadgeType;
    running: boolean;
    debugEnabled: boolean;
    canUpdate: boolean;
    canDownloadAllLogs: boolean;
    lines: LogLine[];
    hostKeyChangedSourceUrl: string | null;
    imageScanGate: { result: Record<string, unknown>; blocked: boolean; action: string | null } | null;
    urls: Record<'debug' | 'cancel' | 'forceStart' | 'deployAnyway' | 'export' | 'downloadAll', string>;
};
