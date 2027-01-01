/** App\Support\ServerLayout::status(): the state that changes without a page load. */
export type ServerLayoutStatus = {
    functional: boolean;
    proxySet: boolean;
    proxyStatus: string;
    proxyConfigurationPending: boolean;
    /** The proxy does not request P-384 certificates yet (the certificates must be reset). */
    proxyCertificatesNeedReset: boolean;
    traefikOutdated: boolean;
    showSentinelStatus: boolean;
    sentinelEnabled: boolean;
    sentinelStatus: 'waiting' | 'in_sync' | 'out_of_sync' | string;
    sentinelExpiresInMilliseconds: number | null;
    traefikDashboardUrl: string | null;
    hostKeyPending: boolean;
};

export type ServerMenuChild = { key: string; label: string; href: string; icon: string; navigate: boolean };

export type ServerMenuItem = {
    key: string;
    /** The route name: the key of a star (components/starred-menu). */
    route: string;
    label: string;
    href: string;
    icon: string;
    group: string;
    disabled: boolean;
    /** The label of the attention mark; null without one. */
    warning: string | null;
    experimental: boolean;
    navigate: boolean;
    /** The warning icon follows the live proxy or Sentinel state. */
    tracks: 'proxy' | 'sentinel' | null;
    children: ServerMenuChild[];
};

/** The `serverLayout` prop (App\Support\ServerLayout::props()). */
export type ServerLayoutData = {
    uuid: string;
    name: string;
    isCoolifyHost: boolean;
    menu: { group: string; items: ServerMenuItem[] }[];
    searchItems: { label: string; breadcrumb: string; search_text: string; href: string; navigate: boolean }[];
    switcher: { uuid: string; name: string; href: string; functional: boolean }[];
    status: ServerLayoutStatus;
    canManageProxy: boolean;
    showProxyActions: boolean;
    /** Domains that the proxy of this server forwards to a cluster. */
    forwardedHosts: string[];
    starred: boolean;
    urls: {
        show: string;
        proxy: string;
        sentinel: string;
        status: string;
        star: string;
        proxyStart: string;
        proxyRestart: string;
        proxyStop: string;
        proxyCheck: string;
        /** Append /{activityId}. */
        activity: string;
    };
};

/** LinkServerCloudProvider::linkable(): an entry of the "Link provider" menu. */
export type LinkableProvider = {
    provider: string;
    label: string;
    manualLabel: string;
    manualPlaceholder: string;
    tokens: { value: number; label: string }[];
};
