import type { DomainParts } from '@/components/ui/DomainInput.svelte';

/** A domain row of Sections\PreviewDeploymentsSection::rowProps() (preview-domains.blade.php). */
export type PreviewDomainRow = {
    /** sha256 of URL and service: the id of the row in the domain endpoints. */
    key: string;
    url: string;
    display: string;
    service: string | null;
    redirect: 'www' | 'non-www' | 'both';
    internalPort: number | null;
    hasPortOverride: boolean;
    dnsStatus: 'ok' | 'failed' | 'skipped' | 'checking' | 'pending' | string;
    dnsMessage: string;
    editParts: DomainParts;
};

/** A preview of Sections\PreviewDeploymentsSection::previewProps(). */
export type Preview = {
    id: number;
    pullRequestId: number;
    status: string;
    isStopped: boolean;
    fqdn: string | null;
    pullRequestHtmlUrl: string | null;
    /** The restart count of the "Restart limit reached" badge; null without the badge. */
    restartLimitCount: number | null;
    dockerTag: string | null;
    deploymentLogsUrl: string;
    runtimeLogsUrl: string;
    isCompose: boolean;
    composeServices: string[];
    domains: PreviewDomainRow[];
    /** The approval of a fork pull request (Sections\PreviewDeploymentsSection::approvalProps()). */
    approval:
        | { state: 'waiting'; commit: string; commitUrl: string | null; isForkPullRequest: boolean | null; canApprove: boolean }
        | { state: 'waited' | 'approved'; commit: string }
        | null;
};

/** The sectionProps of components/resource/sections/PreviewDeployments.svelte. */
export type PreviewDeploymentsProps = {
    canUpdate: boolean;
    canDeploy: boolean;
    canDelete: boolean;
    gitBased: boolean;
    isGithubAppSource: boolean;
    buildPack: string;
    isPreviewDeploymentsEnabled: boolean;
    isPrDeploymentsPublicEnabled: boolean;
    isPrDeploymentsPublicApprovalRequired: boolean;
    useProductionValuesInPreviews: boolean;
    previewUrlTemplate: string;
    previewServerName: string | null;
    forceHttps: boolean;
    previews: Preview[];
    urls: {
        settings: string;
        forkApproval: string;
        approve: string;
        template: string;
        pullRequests: string;
        add: string;
        deploy: string;
        manual: string;
        stop: string;
        delete: string;
        dockerTag: string;
        domains: string;
    };
};
