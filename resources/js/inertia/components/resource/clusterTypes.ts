import type { ResourceLive } from './types';

/** An item of ClusterMenu.svelte. `key` and `href` are null for a v4 page that clusters do not have yet (disabled). */
export type ClusterMenuItem = {
    key: string | null;
    label: string;
    icon: string;
    href: string | null;
    active: boolean;
    experimental: boolean;
    /** The in-page sections (cards): in the command palette, and under the active item with showSections. */
    sections: { id: string; label: string }[];
    showSections: boolean;
};

export type ClusterMenuData = {
    label: string;
    starredMenu: string;
    /** The page of the stack, for a service of a stack. */
    backToStack: string | null;
    groups: { group: string; items: ClusterMenuItem[] }[];
};

export type ClusterLink = { badge: string; muted: boolean; text: string; href: string | null; external: boolean; service: string | null };

/** ClusterResourceLayout::moveProps(): the "Move to another server" dialog for the selected servers. */
export type ClusterMove = {
    sources: { value: string; label: string }[];
    targets: { value: string; label: string; description: string | null; disabled: boolean }[];
    recovery: { source: string; error: string | null } | null;
    group: string[];
    image: { error: string | null } | null;
};

/** ClusterResourceLive::props(). */
export type ClusterLive = {
    status: string;
    isRunning: boolean;
    containerPresent: boolean;
    /** The status in the top bar: of the stack on the pages of a stack service. */
    barStatus: string;
    /** null: no star (a stack and its services). */
    starred: boolean | null;
    deployingUrl: string | null;
    links: ClusterLink[];
    /** null: no configuration checker (a stack). */
    checker: ResourceLive['checker'] | null;
    callouts: {
        // cluster-application
        socketServers?: string[] | null;
        architecture?: { image: string; error: string } | null;
        preview?: { number: number; url: string | null; parentName: string; parentHref: string } | null;
        // cluster-stack
        deployError?: string | null;
        isDeploying?: boolean;
        socketServices?: { service: string; server: string | null }[];
    };
};

/** The `layout` prop of a cluster page: App\Http\Controllers\Web\Resource\ClusterResourceLayout::props(). */
export type ClusterLayoutData = {
    type: 'cluster-application' | 'cluster-stack';
    uuid: string;
    name: string;
    kind: 'application' | 'database' | 'stack';
    inStack: boolean;
    hasGitSource: boolean;
    menu: ClusterMenuData;
    /** The menu of the stack, one level above the menu of its service. */
    stackMenu: ClusterMenuData | null;
    searchItems: { label: string; breadcrumb: string; search_text: string; href: string; navigate: boolean }[] | null;
    canDeploy: boolean;
    canUpdate: boolean;
    live: ClusterLive;
    move: ClusterMove | null;
    urls: { status: string; section: string; star: string; action: string };
};
