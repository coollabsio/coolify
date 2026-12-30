import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

/** App\Support\ClusterPageMenu::props(): an item of the page menu. */
export type PageMenuItem = {
    key: string;
    label: string;
    icon: string;
    /** The route name: the key of a star (components/starred-menu); null for a link to another page. */
    route: string | null;
    href: string | null;
    disabled: boolean;
    navigate: boolean;
    warning: boolean;
    upgrade: boolean;
};

export type PageMenuData = {
    menu: { group: string; items: PageMenuItem[] }[];
    searchItems: { label: string; breadcrumb: string; search_text: string; href: string; navigate: boolean }[];
};

/** The `clusterLayout` prop (App\Support\ClusterLayout::props()). */
export type ClusterLayoutData = PageMenuData & {
    uuid: string;
    name: string;
    network: { hasStatus: boolean; showsBadge: boolean; label: string; type: StatusBadgeType; isReconciling: boolean };
};

/** The `nodeLayout` prop (App\Support\NodeLayout::props()). */
export type NodeLayoutData = PageMenuData & {
    uuid: string;
    name: string;
    cluster: { name: string; href: string | null } | null;
    status: { status: string; type: StatusBadgeType };
};

/** The props of every cluster page (App\Http\Controllers\Web\Cluster\ClusterPageController). */
export type ClusterPageProps = {
    clusterLayout: ClusterLayoutData;
    canUpdate: boolean;
    /** The prefix of the action endpoints of this cluster (ClusterActionController). */
    actionUrl: string;
};
