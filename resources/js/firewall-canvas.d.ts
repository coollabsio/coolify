/** Types of firewall-canvas.js for components/cluster/FirewallCanvas.svelte (App\Support\ClusterPageData). */
export type FirewallCanvasNode = { id: string; type: 'node' | 'workload'; name: string; subtitle: string; status: string };

export type FirewallCanvasRule = {
    uuid: string;
    sourceType: 'node' | 'workload';
    sourceUuid: string;
    destinationUuid: string;
    protocol: string;
    port: number;
    managed?: boolean;
};

export type FirewallCanvasConnection = { id: string; source: string; destination: string; rules: FirewallCanvasRule[] };

export type FirewallCanvasConfig = { nodes: FirewallCanvasNode[]; rules: FirewallCanvasRule[]; storageKey: string };

/** What Alpine gives the component on a Livewire page ($refs, $wire, $nextTick). */
export type FirewallCanvasHost = {
    $refs: { viewport?: HTMLElement; editor?: HTMLElement };
    $wire: {
        createFirewallRule(sourceType: string, sourceUuid: string, destinationUuid: string, protocol: string, port: number): Promise<FirewallCanvasRule | null>;
        removeFirewallRule(uuid: string): Promise<void>;
    };
    $nextTick(callback: () => void): void;
};

export type FirewallCanvas = FirewallCanvasConfig & {
    connections: FirewallCanvasConnection[];
    selectedConnectionId: string | null;
    draft: { source: string; sourceX: number; sourceY: number; x: number; y: number } | null;
    dragging: { nodeId: string } | null;
    pan: { x: number; y: number };
    zoom: number;
    protocol: string;
    port: number | string | null;
    saving: boolean;
    readonly canvasSize: { width: number; height: number };
    readonly hasWorkloadTargets: boolean;
    readonly selectedConnection: FirewallCanvasConnection | null;
    readonly relatedConnections: FirewallCanvasConnection[];
    init(): void;
    replaceRules(rules: FirewallCanvasRule[]): void;
    isDropTarget(nodeId: string): boolean;
    canStartConnection(source: string): boolean;
    nodeName(nodeId: string): string;
    connectionLabel(connection: FirewallCanvasConnection | null): string;
    selectConnection(connectionId: string): void;
    updateViewportScroll(): void;
    editorStyle(): Record<string, string>;
    position(nodeId: string): { x: number; y: number };
    connectionPoints(connection: FirewallCanvasConnection): { x1: number; y1: number; x2: number; y2: number };
    isManagedConnection(connection: FirewallCanvasConnection): boolean;
    hasReverseConnection(connection: FirewallCanvasConnection): boolean;
    isVisibleConnection(connection: FirewallCanvasConnection): boolean;
    startDrag(event: PointerEvent, nodeId: string): void;
    moveDrag(event: PointerEvent): void;
    finishDrag(): void;
    startConnection(event: PointerEvent): void;
    addRule(): Promise<void>;
    removeRule(ruleUuid: string): Promise<void>;
    closeEditor(): void;
    zoomBy(amount: number): void;
    resetView(): void;
};

export function firewallCanvas<T extends object>(config: FirewallCanvasConfig & T): FirewallCanvas & T;
