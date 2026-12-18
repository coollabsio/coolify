/** The `layout` prop of pages/Resource/Configuration.svelte: App\Http\Controllers\Web\Resource\ResourceLayout::props(). */
export type ResourceType = 'application' | 'database' | 'service';

export type ResourceMenuItem = {
    /** The route name. */
    key: string;
    label: string;
    href: string;
    icon: string;
    active: boolean;
    /** false: a full page load (Blade: no wire:navigate). */
    navigate: boolean;
    beta: boolean;
    /** SecurityStatusType value: update_now (red dot) or update_available (yellow dot). */
    security: string | null;
    /** deployment: the deployment dot; servers: the server warning; missing-env: the red dot of missing variables. */
    badge: 'deployment' | 'servers' | 'missing-env' | null;
    /** The in-page sections (cards) of the page, for the command palette. */
    sections: { id: string; label: string }[];
};

export type ResourceLink = { href: string; label: string; badge: { class: string; text: string } | null; git: string | null };

export type ConfigurationChange = Record<string, unknown> & {
    section?: string;
    key?: string;
    label?: string;
    type?: string;
};

export type ConfigurationDiff = {
    count?: number;
    requires_build?: boolean;
    build_reasons?: string[];
    changes?: ConfigurationChange[];
    [key: string]: unknown;
};

export type ResourceLive = {
    status: string;
    starred: boolean;
    restartLimit: { count: number } | null;
    checker: {
        missingVariables: string[];
        show: boolean;
        hash: string | null;
        diff: ConfigurationDiff;
        canRestart: boolean;
    };
    // application
    buildPack?: string;
    isSwarm?: boolean;
    needsComposeFile?: boolean;
    containerPresent?: boolean;
    stoppedAfterRestartLimit?: boolean;
    links?: ResourceLink[] | null | string[];
    deploying?: boolean;
    serverWarning?: string | null;
    imageScanGate?: { result: Record<string, unknown>; action: string | null; vulnerabilitiesUrl: string; deploymentUrl: string } | null;
    // database
    serverStatus?: boolean;
    // database and service
    isDeploymentProgress?: boolean;
    runningActivityId?: number | null;
    // service
    isDeployable?: boolean;
};

export type ResourceLayoutData = {
    type: ResourceType;
    uuid: string;
    name: string;
    menu: { group: string; items: ResourceMenuItem[] }[];
    searchItems: { label: string; breadcrumb: string; search_text: string; href: string; navigate: boolean }[];
    canDeploy: boolean;
    canUpdate: boolean;
    canStop: boolean;
    live: ResourceLive;
    texts: { dockerCleanup: string; nonPersistent: string; serviceStop: string; nixpacksDeprecated: string };
    urls: {
        status: string;
        check: string;
        star: string;
        /** The action endpoint with the placeholder __action__. */
        action: string;
        /** The client appends /{activityId}. */
        activity: string;
        healthcheck: string | null;
        environmentVariables: string;
        configuration: string;
    };
};
