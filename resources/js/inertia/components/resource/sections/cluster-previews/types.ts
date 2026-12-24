import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

export type ClusterPreview = {
    uuid: string;
    number: number;
    status: string;
    statusType: StatusBadgeType;
    /** The preview is being deleted: no menus and no domain change. */
    removing: boolean;
    fromFork: boolean;
    isStopped: boolean;
    containerPresent: boolean;
    /** Comma-separated. */
    domains: string;
    previewUrl: string | null;
    pullRequestUrl: string | null;
    url: string;
    deploymentLogsUrl: string;
    runtimeLogsUrl: string;
};

/** Sections\ClusterPreviewsSection::props(). */
export type ClusterPreviewsProps = {
    name: string;
    canUpdate: boolean;
    canDeploy: boolean;
    pullRequestHost: string | null;
    settings: {
        isPreviewDeploymentsEnabled: boolean;
        isPrDeploymentsPublicEnabled: boolean;
        previewUsesProductionValues: boolean;
        previewUrlTemplate: string;
    };
    previews: ClusterPreview[];
    urls: Record<'settings' | 'template' | 'deploy' | 'pullRequests' | 'deployPullRequest' | 'redeploy' | 'stop' | 'start' | 'delete' | 'domains', string>;
};
