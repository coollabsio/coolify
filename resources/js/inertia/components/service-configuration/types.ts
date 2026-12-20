/** One compose application or database of a service (ServiceStackResourceController::resourcesProps()). */
export type StackResource = {
    id: number;
    uuid: string;
    type: 'application' | 'database';
    /** The headline of the human name, else of the name. */
    name: string;
    /** The headline of the name: the text that the delete and convert confirmations ask for. */
    confirmationName: string;
    image: string | null;
    status: string;
    statusType: 'success' | 'warning' | 'error';
    isRunning: boolean;
    isRemovedFromCompose: boolean;
    configurationRequired: boolean;
    description: string | null;
    /** The restart count when Coolify stopped the container after the restart limit, else null. */
    restartLimit: number | null;
    backupsUrl: string | null;
    domainsUrl: string | null;
    canRestart: boolean;
    settings: StackResourceSettingsData;
    urls: { save: string; restart: string; publicAccess: string; delete: string; convert: string };
};

/** The state of Livewire Project\Service\Index (the settings dialog). */
export type StackResourceForm = {
    humanName: string | null;
    description: string | null;
    image: string | null;
    excludeFromStatus: boolean;
    isLogDrainEnabled: boolean;
    maxRestartCount: number | string;
    isGzipEnabled: boolean;
    isStripprefixEnabled: boolean;
    certificateResolverMode: 'server' | 'none' | 'custom';
    certificateResolverName: string | null;
    /** Databases only. */
    publicPort?: number | string | null;
    publicPortTimeout?: number | string | null;
    isPublic?: boolean;
};

export type StackResourceSettingsData = {
    form: StackResourceForm;
    canUpdate: boolean;
    canDelete: boolean;
    imageRequired: boolean;
    showDomainSummary: boolean;
    domainCount: number;
    domainsUrl: string;
    gzipLocked: boolean;
    showCertificateResolver: boolean;
    serverCertificateResolver: string;
    publicUrl: string | null;
    /** Databases: the "Proxy Logs" dialog of the {uuid}-proxy container while public. */
    proxyLogs: { container: string; timezone: string | null; maxLines: number; canExportRawLogs: boolean; urls: Record<'logs' | 'copy' | 'download', string> } | null;
};
