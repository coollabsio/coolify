<script lang="ts">
    // livewire/node-cluster/firewall-canvas.blade.php: the traffic map. resources/js/firewall-canvas.js holds its state
    // and geometry for both UIs; this component gives it what Alpine gives it on the Livewire page. Like wire:ignore,
    // the map keeps its first nodes and rules, and gets later rules through replaceRules().
    import { tick, untrack } from 'svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { firewallCanvas, type FirewallCanvasConfig, type FirewallCanvasConnection, type FirewallCanvasHost, type FirewallCanvasRule } from '../../../firewall-canvas.js';

    let { config, canUpdate, wire }: {
        config: FirewallCanvasConfig;
        canUpdate: boolean;
        /** The server calls of the map. */
        wire: FirewallCanvasHost['$wire'];
    } = $props();

    const refs = $state<FirewallCanvasHost['$refs']>({});
    const canvas = $state(untrack(() => firewallCanvas<FirewallCanvasHost>({
        ...$state.snapshot(config),
        $refs: refs,
        $wire: wire,
        // Alpine runs it in a timeout after the DOM update.
        $nextTick: (callback) => void tick().then(() => setTimeout(callback)),
    })));
    canvas.init();

    // Alpine's x-show shows an element in the next animation frame. So the click that selects a connection is not a
    // click outside the editor, and the position of the editor is calculated from its expected size.
    let editorShown = $state(false);
    $effect(() => {
        const isSelected = canvas.selectedConnection !== null;
        if (!isSelected) {
            editorShown = false;
            return;
        }
        const frame = requestAnimationFrame(() => (editorShown = true));

        return () => cancelAnimationFrame(frame);
    });

    export function replaceRules(rules: FirewallCanvasRule[]): void {
        canvas.replaceRules(rules);
    }

    function closeOnOutsideClick(event: MouseEvent): void {
        const target = event.target as Node;
        if (editorShown && target.isConnected && !refs.editor?.contains(target)) {
            canvas.closeEditor();
        }
    }

    const hidden = (shown: boolean): string | undefined => (shown ? undefined : 'display: none;');
    const styleText = (styles: Record<string, string>): string => Object.entries(styles).map(([name, value]) => `${name}: ${value};`).join(' ');
    const ruleLabel = (rule: FirewallCanvasRule): string => `${rule.protocol.toUpperCase()}${rule.protocol === 'icmp' ? '' : ` / ${rule.port}`} ×`;
    const lineEnds = (connection: FirewallCanvasConnection) => {
        const { x1, y1, x2, y2 } = canvas.connectionPoints(connection);
        return { x1, y1, x2, y2 };
    };
</script>

<svelte:document onclick={closeOnOutsideClick} />

<div class="relative overflow-hidden rounded-[calc(0.5rem-1px)] bg-neutral-50 dark:bg-black/20">
    <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 bg-white px-3 py-2 dark:border-white/[0.08] dark:bg-white/[0.04]">
        <p class="flex items-center gap-1.5 text-xs text-neutral-500 dark:text-fg-dim">
            <span class="inline-flex items-center gap-1 rounded-full border border-warning-600 px-1.5 py-px font-medium text-warning-700 dark:border-warning dark:text-warning">Allow traffic <Reicon name="arrow-right" class="size-3" /></span>
            Drag it onto an application to let this card send traffic to that application. Click a line to choose the ports.
        </p>
        <div class="flex items-center gap-1">
            <button type="button" class="button" aria-label="Zoom out" onclick={() => canvas.zoomBy(-0.1)}>−</button>
            <span class="min-w-12 text-center text-xs text-neutral-500">{Math.round(canvas.zoom * 100)}%</span>
            <button type="button" class="button" aria-label="Zoom in" onclick={() => canvas.zoomBy(0.1)}>+</button>
            <button type="button" class="button" onclick={() => canvas.resetView()}>Reset</button>
        </div>
    </div>

    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div bind:this={refs.viewport} class="relative h-[34rem] overflow-auto overscroll-contain bg-local bg-size-[20px_20px] bg-[radial-gradient(circle,var(--color-neutral-300)_1px,transparent_1px)] dark:bg-[radial-gradient(circle,rgb(255_255_255/0.12)_1px,transparent_1px)]"
        onscroll={() => canvas.updateViewportScroll()} onpointermove={(event) => canvas.moveDrag(event)} onpointerup={() => canvas.finishDrag()}>
        <div class="absolute left-0 top-0 origin-top-left"
            style="width:{canvas.canvasSize.width}px;height:{canvas.canvasSize.height}px;transform:translate({canvas.pan.x}px,{canvas.pan.y}px) scale({canvas.zoom})">
            {#each canvas.connections as connection (connection.id)}
                <svg style={hidden(canvas.isVisibleConnection(connection))} class="pointer-events-none absolute inset-0 size-full overflow-visible" aria-hidden="true">
                    <g>
                        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
                        <line class="pointer-events-auto cursor-pointer stroke-transparent" stroke-width="18" {...lineEnds(connection)} onclick={() => canvas.selectConnection(connection.id)} />
                        <line class={canvas.selectedConnectionId === connection.id ? 'stroke-warning-300' : 'stroke-warning'} stroke-width="2.5"
                            stroke-dasharray={canvas.isManagedConnection(connection) ? null : '8 6'}
                            marker-start={canvas.hasReverseConnection(connection) ? 'url(#firewall-canvas-arrow)' : null}
                            marker-end="url(#firewall-canvas-arrow)" {...lineEnds(connection)} />
                    </g>
                </svg>
            {/each}

            <svg class="pointer-events-none absolute inset-0 size-full overflow-visible" aria-hidden="true">
                <defs>
                    <marker id="firewall-canvas-arrow" markerWidth="8" markerHeight="8" refX="7" refY="4" orient="auto-start-reverse">
                        <path d="M0,0 L8,4 L0,8 z" class="fill-warning" />
                    </marker>
                </defs>
                <line style={hidden(canvas.draft !== null)} class="stroke-warning" stroke-width="2" stroke-dasharray="6 6"
                    x1={canvas.draft?.sourceX ?? 0} y1={canvas.draft?.sourceY ?? 0} x2={canvas.draft?.x ?? 0} y2={canvas.draft?.y ?? 0} />
            </svg>

            {#each canvas.nodes as node (node.id)}
                <article data-firewall-node={node.id}
                    class={[
                        'group absolute flex h-[104px] w-56 touch-none cursor-move select-none flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-[box-shadow,border-color] dark:border-white/[0.1] dark:bg-neutral-900',
                        canvas.isDropTarget(node.id) && 'border-warning! ring-2 ring-warning/40',
                        canvas.draft && !canvas.isDropTarget(node.id) && canvas.draft.source !== node.id && 'opacity-50',
                        canvas.dragging?.nodeId === node.id && 'z-10 shadow-lg',
                    ]}
                    style="transform:translate3d({canvas.position(node.id).x}px,{canvas.position(node.id).y}px,0)"
                    onpointerdown={(event) => canvas.startDrag(event, node.id)}>
                    <div class="flex min-w-0 items-start justify-between gap-2">
                        <div class="min-w-0">
                            <p class="truncate text-sm font-semibold">{node.name}</p>
                            <p class="truncate text-[11px] text-neutral-500 dark:text-fg-dim">{node.subtitle}</p>
                        </div>
                        <span class="table-badge shrink-0">{node.type === 'node' ? 'Server' : 'App'}</span>
                    </div>
                    <div class="mt-auto flex items-center justify-between gap-2">
                        <span class="text-[11px] text-neutral-500 dark:text-fg-dim">{node.status}</span>
                        {#if canUpdate}
                            <button type="button" data-connector style={hidden(canvas.canStartConnection(node.id))}
                                class="flex cursor-crosshair items-center gap-1 rounded-full border border-warning-600 bg-white px-2 py-0.5 text-[11px] font-medium text-warning-700 shadow-sm transition hover:bg-warning-50 dark:border-warning dark:bg-neutral-900 dark:text-warning dark:hover:bg-warning/10"
                                aria-label="Allow traffic from {node.name}" title="Drag to an application to allow traffic from {node.name}"
                                onpointerdown={(event) => canvas.startConnection(event)}>
                                Allow traffic
                                <Reicon name="arrow-right" class="size-3" />
                            </button>
                        {/if}
                    </div>
                </article>
            {/each}
        </div>

        <div bind:this={refs.editor} style="{styleText(canvas.editorStyle())}{editorShown ? '' : ' display: none;'}"
            class="absolute z-20 max-h-[calc(100%-1.5rem)] w-[min(24rem,calc(100%-1.5rem))] overflow-y-auto rounded-xl border border-neutral-200 bg-white p-4 shadow-xl dark:border-white/[0.1] dark:bg-neutral-900">
            <div class="mb-3 flex items-start justify-between gap-3">
                <div>
                    <p class="text-sm font-semibold">Allowed traffic</p>
                    <p class="text-xs text-neutral-500 dark:text-fg-dim">No connection means that traffic is denied.</p>
                </div>
                <button type="button" aria-label="Close connection editor" onclick={() => canvas.closeEditor()}
                    class="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-neutral-500 outline-0 transition-colors hover:bg-neutral-100 hover:text-black focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                    <Reicon name="x" class="size-4" />
                </button>
            </div>

            <div class="mb-3 flex flex-col gap-3">
                {#each canvas.relatedConnections as connection (connection.id)}
                    <div class="rounded-lg border border-neutral-200 p-3 dark:border-white/[0.08]">
                        <dl class="mb-2 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs">
                            <dt class="text-neutral-500 dark:text-fg-dim">From</dt>
                            <dd class="truncate font-medium" title={canvas.nodeName(connection.source)}>{canvas.nodeName(connection.source)}</dd>
                            <dt class="text-neutral-500 dark:text-fg-dim">To</dt>
                            <dd class="truncate font-medium" title={canvas.nodeName(connection.destination)}>{canvas.nodeName(connection.destination)}</dd>
                        </dl>
                        <div class="flex flex-wrap gap-2">
                            {#each connection.rules as rule (rule.uuid)}
                                {#if rule.managed}
                                    <span class="table-badge" title="Open for the domain of the application. Remove the domain or the ingress role of the server to close it.">{rule.protocol.toUpperCase()} / {rule.port} · Domain</span>
                                {:else}
                                    <button type="button" class="table-badge cursor-pointer" disabled={canvas.saving} onclick={() => canvas.removeRule(rule.uuid)}>{ruleLabel(rule)}</button>
                                {/if}
                            {/each}
                            {#if connection.rules.length === 0}
                                <span class="text-xs text-neutral-500 dark:text-fg-dim">No allowed traffic in this direction.</span>
                            {/if}
                        </div>
                    </div>
                {/each}
            </div>

            {#if canUpdate}
                <form class="grid grid-cols-[1fr_1fr_auto] items-end gap-2" onsubmit={(event) => { event.preventDefault(); canvas.addRule(); }}>
                    <label class="mb-0! flex flex-col gap-1.5 text-sm font-medium">Protocol
                        <select bind:value={canvas.protocol} class="select w-full">
                            <option value="tcp">TCP</option>
                            <option value="udp">UDP</option>
                            <option value="icmp">ICMP</option>
                        </select>
                    </label>
                    <label class="mb-0! flex flex-col gap-1.5 text-sm font-medium">Port
                        <input bind:value={canvas.port} disabled={canvas.protocol === 'icmp'} type="number" min="1" max="65535" class="input" />
                    </label>
                    <button type="submit" class="button button-highlighted" disabled={canvas.saving} title="Add to {canvas.connectionLabel(canvas.selectedConnection)}">Allow</button>
                </form>
            {/if}
        </div>

        {#if canvas.nodes.length === 0}
            <div class="absolute inset-0 flex items-center justify-center">
                <Empty size="sm" title="No applications" description="Deploy an application to add it to the traffic map." iconName="layers" />
            </div>
        {:else if !canvas.hasWorkloadTargets}
            <div class="pointer-events-none absolute inset-0 flex items-center justify-center">
                <div class="rounded-xl border border-neutral-200 bg-white/95 px-5 py-4 text-center shadow-lg dark:border-white/[0.1] dark:bg-neutral-900/95">
                    <p class="text-sm font-medium">No applications in this cluster</p>
                    <p class="mt-1 text-xs text-neutral-500 dark:text-fg-dim">Deploy an application before creating traffic rules.</p>
                </div>
            </div>
        {/if}
    </div>
</div>
