/** Types of cluster-map.js for components/dashboard/ClusterMap.svelte (App\Actions\Dashboard\LoadClusterMap). */
export type ClusterMapStatus = { status: string; statusType: string };
export type ClusterMapApp = ClusterMapStatus & { uuid: string; name: string; href: string | null };
export type ClusterMapServer = ClusterMapStatus & { uuid: string; name: string; href: string; ingress: string; ingressType: string; apps: ClusterMapApp[] };
export type ClusterMapCluster = ClusterMapStatus & {
    uuid: string;
    name: string;
    href: string;
    firewallHref: string;
    servers: ClusterMapServer[];
    rules: { uuid: string; sourceType: string; sourceUuid: string; destinationUuid: string; protocol: string; port: number }[];
    ingress: { appUuid: string; domains: string[]; ports: number[] }[];
};
export type ClusterMapDockerServer = ClusterMapStatus & { uuid: string; name: string; href: string };
export type ClusterMapData = {
    clusters: ClusterMapCluster[];
    dockerServers: ClusterMapDockerServer[];
    dockerServersTotal: number;
    serversHref: string;
};

export type ClusterMapRect = { x: number; y: number; width: number; height: number };

export type ClusterMapEdge = {
    id: string;
    kind: 'firewall' | 'ingress';
    clusterUuid: string;
    firewallHref: string;
    path: string;
    bidirectional: boolean;
    domains: string[];
    label: (ClusterMapRect & { text: string }) | null;
    directions: { from: string; to: string; rules: { uuid: string; text: string }[] }[];
};

/** What Alpine gives the component on a Livewire page. */
export type ClusterMapHost = {
    $refs: { viewport?: HTMLElement };
    $wire: { map: ClusterMapData };
    $nextTick(callback: () => void): void;
    $watch(expression: string, callback: (value: never) => void): void;
};

export type ClusterMap = {
    map: Record<'serverPadding' | 'serverHeaderHeight' | 'appHeight' | 'appGap' | 'serverWidth', number>;
    data: ClusterMapData;
    layout: {
        size: { width: number; height: number };
        internet: Record<string, ClusterMapRect>;
        dockerServers: Record<string, ClusterMapRect>;
    };
    edges: ClusterMapEdge[];
    showTraffic: boolean;
    zoom: number;
    viewportHeight: number;
    hoveredEdgeId: string | null;
    pinnedEdgeId: string | null;
    panning: { moved: boolean } | null;
    readonly activeEdge: ClusterMapEdge | null;
    init(): void;
    destroy(): void;
    fit(): void;
    toggleTraffic(): void;
    zoomBy(amount: number): void;
    onWheel(event: WheelEvent): void;
    startPan(event: PointerEvent): void;
    movePan(event: PointerEvent): void;
    finishPan(): void;
    updateViewportScroll(): void;
    frameStyle(rect: ClusterMapRect): string;
    relativeStyle(rect: ClusterMapRect, parent: ClusterMapRect): string;
    frame(id: string): ClusterMapRect;
    serverRect(clusterUuid: string, serverUuid: string): ClusterMapRect;
    isEdgeActive(edge: ClusterMapEdge): boolean;
    isAppHighlighted(clusterUuid: string, appUuid: string): boolean;
    isServerHighlighted(clusterUuid: string, serverUuid: string): boolean;
    pinEdge(edgeId: string): void;
    refreshPopover(): void;
    popoverStyle(): Record<string, string>;
    startPopoverDrag(event: PointerEvent): void;
    movePopoverDrag(event: PointerEvent): void;
    endPopoverDrag(): void;
};

export const TRAFFIC_STORAGE_KEY: string;

export function clusterMap(): ClusterMap;
