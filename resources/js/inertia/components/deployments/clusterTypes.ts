/** The props of Sections\ClusterDeploymentsSection. */
export type ClusterDeploymentRow = {
    /** An event is a change that Sentinel made alone: it has no log page (href is null). */
    kind: 'deployment' | 'build' | 'event';
    uuid: string;
    href: string | null;
    status: string;
    statusType: string;
    source: string;
    revision: string | null;
    commitUrl?: string | null;
    image: string | null;
    imageTitle: string | null;
    createdAt: string;
    age: string;
    duration: string;
    node: string | null;
    /** Set when the user can roll back to this deployment. */
    rollbackDeploymentUuid: string | null;
};

export type ClusterDeploymentPage = {
    rows: ClusterDeploymentRow[];
    total: number;
    currentPage: number;
    lastPage: number;
    from: number;
    to: number;
};

export type ClusterFilterOption = { value: string; label: string };

export type ClusterLogLine = { timestamp: string; line: string; stderr: boolean };

/** ClusterDeploymentLog::for(). */
export type ClusterDeploymentState = {
    uuid: string;
    status: string;
    statusType: string;
    isActive: boolean;
    duration: string | null;
    build: {
        uuid: string;
        status: string;
        statusType: string;
        isActive: boolean;
        open: boolean;
        duration: string | null;
        lines: ClusterLogLine[];
    } | null;
    deployStatus: string | null;
    deployStarted: boolean;
    deployOpen: boolean;
    deployNote: string | null;
    lines: ClusterLogLine[];
};
