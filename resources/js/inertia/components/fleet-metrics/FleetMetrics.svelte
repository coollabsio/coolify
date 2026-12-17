<script lang="ts">
    // livewire/fleet/metrics.blade.php (Livewire\Fleet\Metrics): the server filter, the range, live refresh, the KPI
    // tiles, the trend charts, the servers table, and the hottest containers.
    // Props: state (Web\Fleet\MetricsController::state()), urls.data (state() as JSON for ?range=&server=&cmetric=,
    // with poll=1 for the live refresh), urls.enable (POST: Enable metrics), urls.servers (the Servers page).
    import { router } from '@inertiajs/svelte';
    import { onDestroy } from 'svelte';
    import LiveToggle from '@/components/analytics/LiveToggle.svelte';
    import SortHeader from '@/components/analytics/SortHeader.svelte';
    import Sparkline from '@/components/analytics/Sparkline.svelte';
    import { createTrafficTable, type TrafficRow, type TrafficTable } from '@/components/analytics/trafficTable.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { toast, type FlashToast } from '@/lib/toast';
    import TrendCharts from './TrendCharts.svelte';
    import type { MetricsState } from './types';
    import UsageCell from './UsageCell.svelte';

    let { state: initial, urls }: { state: MetricsState; urls: { data: string; enable: string; servers: string } } = $props();

    const chartId = 'fleet-metrics';
    // svelte-ignore state_referenced_locally (the deferred prop loads once; later data comes from urls.data)
    let current = $state(initial);
    let loading = $state<'serverUuid' | 'range' | 'enable' | null>(null);
    let live = $state(false);
    // svelte-ignore state_referenced_locally
    let serverValue = $state<ListboxValue>(initial.serverUuid);
    // svelte-ignore state_referenced_locally
    let rangeValue = $state<ListboxValue>(initial.range);

    const scoped = $derived(current.serverUuid !== '');
    const cpuHelper = $derived(scoped
        ? 'Average usage of all CPU cores on this server. 100% means that all cores are fully busy.'
        : 'Average CPU usage of the servers. The value of each server is the average of all its CPU cores, so 100% means that all cores are fully busy. Servers are not weighted by their number of cores.');

    function apply(next: MetricsState): void {
        current = next;
        serverValue = next.serverUuid;
        rangeValue = next.range;
        const url = new URL(window.location.href);
        for (const [key, value, fallback] of [['range', next.range, '24h'], ['server', next.serverUuid, ''], ['cmetric', next.containerMetric, 'cpu']]) {
            if (value === fallback) {
                url.searchParams.delete(key);
            } else {
                url.searchParams.set(key, value);
            }
        }
        router.replace({ url: url.pathname + url.search, preserveScroll: true, preserveState: true });
    }

    async function load(filters: { range: string; server: string }, field: typeof loading = null, poll = false): Promise<void> {
        loading = field;
        const query = new URLSearchParams({ range: filters.range, server: filters.server, cmetric: current.containerMetric });
        if (poll) {
            query.set('poll', '1');
        }
        try {
            const response = await fetch(`${urls.data}?${query}`, { headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' }, credentials: 'same-origin' });
            // A poll inside the minute of the last one is refused; the page keeps its data.
            if (poll && response.status === 429) {
                return;
            }
            if (!response.ok) {
                throw new Error(String(response.status));
            }
            apply((await response.json()) as MetricsState);
        } catch {
            toast('error', 'Error', 'Could not load the metrics. Reload the page and try again.');
        } finally {
            loading = null;
        }
    }

    // wire:poll.60s="pollData" while live is on; the server refuses a faster poll.
    let timer: ReturnType<typeof setInterval> | null = null;
    function setLive(on: boolean): void {
        live = on;
        if (timer) {
            clearInterval(timer);
            timer = null;
        }
        if (on) {
            load({ range: current.range, server: current.serverUuid }, null, true);
            timer = setInterval(() => load({ range: current.range, server: current.serverUuid }, null, true), 60_000);
        }
    }
    onDestroy(() => timer && clearInterval(timer));

    function setRange(value: ListboxValue): Promise<void> {
        // Every refresh fetches the full range from each server over SSH, so a new range starts paused.
        setLive(false);

        return load({ range: String(value ?? '24h'), server: current.serverUuid }, 'range');
    }

    async function enableMetrics(): Promise<void> {
        loading = 'enable';
        try {
            const response = await fetch(urls.enable, {
                method: 'POST',
                headers: { Accept: 'application/json', 'Content-Type': 'application/json', 'X-Requested-With': 'XMLHttpRequest', 'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '' },
                credentials: 'same-origin',
                body: JSON.stringify({ range: current.range, server: current.serverUuid, cmetric: current.containerMetric }),
            });
            if (!response.ok) {
                throw new Error(String(response.status));
            }
            const body = (await response.json()) as { toasts: FlashToast[]; state: MetricsState };
            apply(body.state);
            body.toasts.forEach((item) => toast(item.type ?? 'success', item.title, item.description ?? ''));
        } catch {
            toast('error', 'Error', 'Could not enable metrics. Reload the page and try again.');
        } finally {
            loading = null;
        }
    }

    const serverTable = createTrafficTable(() => current.serverRows, { per: Number.MAX_SAFE_INTEGER, key: 'cpu' });
    const containerTable = createTrafficTable(() => current.topContainers, { per: Number.MAX_SAFE_INTEGER, key: 'cpu' });
    const asTable = (table: unknown) => table as TrafficTable<TrafficRow>;

    const rangeOptions = [
        { value: '24h', label: 'Last 24 hours' },
        { value: '7d', label: 'Last 7 days' },
        { value: '30d', label: 'Last 30 days' },
    ];
    const serverOptions = $derived([{ value: '', label: 'All servers' }, ...current.serverOptions]);
    const serverColumns: [string, string][] = [['cpu', 'CPU'], ['memory', 'Memory'], ['disk', 'Disk'], ['load', 'Load'], ['network', 'Network']];
    const containerColumns: [string, string][] = [['cpu', 'CPU'], ['memUsed', 'Memory'], ['diskBytes', 'Disk'], ['net', 'Network']];
    const health = $derived.by(() => {
        const total = Math.max(1, current.kpis.serversTotal);
        const online = current.kpis.serversOnline;
        const reporting = Math.min(online, current.kpis.serversReporting);
        const attention = Math.min(reporting, current.kpis.needsAttention);

        return { total, healthy: Math.max(0, reporting - attention), attention, noMetrics: online - reporting, offline: Math.max(0, total - online) };
    });
    const tile = 'flex flex-col bg-[var(--coollabs-base)] px-4 py-3';
    const tileLabel = 'text-[11px] font-medium tracking-wide text-neutral-500 uppercase dark:text-fg-dim';
    const tileValue = 'mt-1 text-xl font-semibold tabular-nums text-black dark:text-fg';
</script>

{#snippet loadingOverlay(field: string)}
    {#if loading === field}
        <div class="absolute inset-0 flex items-center justify-center rounded-lg bg-white/70 dark:bg-base/70">
            <Loading compact />
        </div>
    {/if}
{/snippet}

<div class="flex w-full min-w-0 flex-col gap-6">
    <div class="flex flex-col gap-4">
        <div class="min-w-0">
            <h1 class="min-w-0 text-[24px]! leading-7! font-semibold! tracking-tight!">Metrics</h1>
            <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">Resource usage across every server, reported by Sentinel.</p>
        </div>

        {#if current.hasServers}
            <div class="flex flex-wrap items-center gap-2">
                <div class={['relative w-full transition-opacity sm:w-52', loading === 'serverUuid' && 'pointer-events-none opacity-60']}>
                    <Listbox id="serverUuid" options={serverOptions} placeholder="All servers" bind:value={serverValue}
                        onchange={(value) => load({ range: current.range, server: String(value ?? '') }, 'serverUuid')} />
                    {@render loadingOverlay('serverUuid')}
                </div>
                <div class="flex w-full items-center gap-2 sm:ml-auto sm:w-auto">
                    <div class={['relative w-full transition-opacity sm:w-44', loading === 'range' && 'pointer-events-none opacity-60']}>
                        <Listbox id="range" options={rangeOptions} bind:value={rangeValue} onchange={setRange} />
                        {@render loadingOverlay('range')}
                    </div>
                    <LiveToggle bind:live storageKey="metrics-live" restoreLive={current.range === '24h'} title="Turn live refresh on or off (updates every 60 seconds)" onchange={setLive} />
                </div>
            </div>
        {/if}
    </div>

    {#if !current.hasServers}
        <Empty size="sm" title="No server metrics yet" iconName="graph"
            description={current.enableLabel === null ? 'Enable metrics on a server to see fleet resource usage here.' : 'Enable metrics to collect CPU, memory, disk, and network history. This starts Sentinel; your applications keep running.'}>
            <div class="flex flex-wrap items-center justify-center gap-3">
                {#if current.enableLabel !== null}
                    <Button isHighlighted onclick={enableMetrics} loading={loading === 'enable'}>{current.enableLabel}</Button>
                {/if}
                <AppLink class="button" href={urls.servers}>View servers</AppLink>
            </div>
        </Empty>
    {:else}
        <SettingsSection id="metrics-overview-section" title="Overview"
            helper={scoped ? 'Current resource usage for the selected server.' : 'Current resource usage across the selected servers.'}>
            <div class="grid grid-cols-2 gap-px overflow-hidden rounded-lg bg-neutral-200 sm:grid-cols-3 lg:grid-cols-6 dark:bg-white/[0.07]">
                <div class={tile}>
                    <span class={tileLabel}>Servers online</span>
                    <span class={tileValue}>{current.kpis.serversOnline}<span class="text-neutral-400 dark:text-fg-faint">/{current.kpis.serversTotal}</span></span>
                    <div class="mt-auto pt-3">
                        <div class="flex h-9 flex-col justify-center gap-1.5">
                            <div class="flex h-2 overflow-hidden rounded-full bg-neutral-200 dark:bg-white/[0.08] [&>div]:transition-[width] [&>div]:duration-700 [&>div]:ease-out">
                                {#if health.healthy > 0}<div class="bg-emerald-500" style="width: {health.healthy / health.total * 100}%"></div>{/if}
                                {#if health.attention > 0}<div class="bg-orange-400 dark:bg-warning" style="width: {health.attention / health.total * 100}%"></div>{/if}
                                {#if health.noMetrics > 0}<div class="bg-neutral-400 dark:bg-white/30" style="width: {health.noMetrics / health.total * 100}%"></div>{/if}
                                {#if health.offline > 0}<div class="bg-red-500 dark:bg-red-400" style="width: {health.offline / health.total * 100}%"></div>{/if}
                            </div>
                            <div class="flex flex-wrap items-center gap-x-2 text-[10px] text-neutral-500 dark:text-fg-dim">
                                <span>{health.healthy} healthy</span>
                                {#if health.attention > 0}<span class="text-orange-500 dark:text-warning">{health.attention} attention</span>{/if}
                                {#if health.noMetrics > 0}<span title="Coolify can reach these servers, but Sentinel did not return current metrics.">{health.noMetrics} no metrics</span>{/if}
                                {#if health.offline > 0}<span class="text-red-500 dark:text-red-400">{health.offline} offline</span>{/if}
                            </div>
                        </div>
                    </div>
                </div>
                <div class={tile}>
                    <span class="flex items-center {tileLabel}">
                        {scoped ? 'CPU' : 'Fleet CPU'}
                        {#if current.kpis.cpuApproximate}
                            <span class="ml-1.5 cursor-help text-neutral-400 dark:text-fg-faint" title="Averaged across servers; not core-weighted">~</span>
                        {/if}
                    </span>
                    <span class={tileValue}>{current.kpis.cpu}</span>
                    <div class="mt-auto pt-3">
                        <Sparkline id="{chartId}-spark-cpu" values={current.chartData.cpuSpark ?? []} categories={current.chartData.sparkCategories ?? []} color="#3b82f6" label={scoped ? 'CPU' : 'Fleet CPU'} format="percent" />
                    </div>
                </div>
                <div class={tile}>
                    <span class={tileLabel}>{scoped ? 'Memory' : 'Fleet memory'}</span>
                    <span class={tileValue}>{current.kpis.memory}</span>
                    <div class="mt-auto pt-3">
                        <Sparkline id="{chartId}-spark-memory" values={current.chartData.memSpark ?? []} categories={current.chartData.sparkCategories ?? []} color="#8b5cf6" label="Memory used" format="bytes" />
                    </div>
                </div>
                <div class={tile}>
                    <span class={tileLabel}>{scoped ? 'Disk' : 'Fleet disk'}</span>
                    <span class={tileValue}>{current.kpis.disk}</span>
                    <div class="mt-auto pt-3">
                        <Sparkline id="{chartId}-spark-disk" values={current.chartData.diskSpark ?? []} categories={current.chartData.sparkCategories ?? []} color="#ef4444" label={scoped ? 'Disk' : 'Fleet disk'} format="percent" />
                    </div>
                </div>
                <div class={tile}>
                    <span class={tileLabel}>{scoped ? 'Network' : 'Fleet network'}</span>
                    <span class={tileValue}>{current.kpis.network}</span>
                    <div class="mt-auto pt-3">
                        <Sparkline id="{chartId}-spark-network" values={current.chartData.netSpark ?? []} categories={current.chartData.sparkCategories ?? []} color="#10b981" label="Network" format="bytes" />
                    </div>
                </div>
                <div class="col-span-2 sm:col-span-1 {tile}">
                    <span class={tileLabel}>Containers</span>
                    <span class={tileValue}>{current.kpis.containers}</span>
                    <div class="mt-auto pt-3">
                        <div class="flex h-9 flex-col justify-center">
                            {#if current.hottest}
                                <span class="truncate text-[13px] font-medium text-black dark:text-fg">{current.hottest.name}</span>
                                <span class="text-[10px] text-neutral-500 dark:text-fg-dim">hottest, {current.hottest.value}</span>
                            {/if}
                        </div>
                    </div>
                </div>
            </div>
        </SettingsSection>

        <TrendCharts {chartId} data={current.chartData} {cpuHelper} />

        <SettingsSection id="metrics-servers-section" title="Servers" flush helper="Per-server resource pressure. Select a column header to sort.">
            <div class="data-table">
                <div class="data-table-header fleet-servers-table-grid border-b-0!">
                    <SortHeader table={asTable(serverTable)} column="name" label="Server" text class="justify-self-start" />
                    {#each serverColumns as [column, label] (column)}
                        <SortHeader table={asTable(serverTable)} {column} {label} text dir="desc" class="justify-self-start"
                            title={column === 'cpu' ? 'Sort by CPU. 100% means that all cores of the server are fully busy.' : null} />
                    {/each}
                    <SortHeader table={asTable(serverTable)} column="containers" label="Containers" class="justify-self-end" />
                </div>
                <div class="flex flex-col">
                    {#each serverTable.shown as row (row.uuid)}
                        <div class="data-table-row fleet-servers-table-grid border-t border-neutral-200 dark:border-white/[0.07]">
                            <div class="flex min-w-0 items-center gap-2">
                                <AppLink href={row.url} class="min-w-0 truncate text-[13px] font-medium text-black hover:underline dark:text-fg">{row.name}</AppLink>
                                {#if !row.online}
                                    <span class="table-badge table-badge-warning shrink-0">Offline</span>
                                {:else if !row.reporting}
                                    <span class="table-badge shrink-0" title="Coolify can reach this server, but Sentinel did not return current metrics.">No metrics</span>
                                {/if}
                            </div>
                            <div><UsageCell cell={row.cpu} /></div>
                            <div><UsageCell cell={row.memory} /></div>
                            <div><UsageCell cell={row.disk} /></div>
                            <div class="text-[13px] tabular-nums text-neutral-600 dark:text-fg-dim">{row.load}</div>
                            <div class="text-[13px] tabular-nums text-neutral-600 dark:text-fg-dim">{row.network}</div>
                            <div class="text-right text-[13px] tabular-nums text-neutral-600 dark:text-fg-dim">{row.containers}</div>
                        </div>
                    {/each}
                </div>
            </div>
        </SettingsSection>

        <SettingsSection id="metrics-containers-section" title="Hottest containers" flush
            helper={scoped ? 'Busiest containers on this server, sortable by resource usage.' : 'Busiest containers across the fleet, sortable by resource usage.'}>
            {#if current.topContainers.length === 0}
                <div class="p-4">
                    <Empty size="sm" title="No container metrics" description="Container metrics need a Sentinel build with the bulk endpoints." />
                </div>
            {:else}
                <div class="data-table">
                    <div class="data-table-header fleet-containers-table-grid border-b-0!">
                        <span class="text-center">#</span>
                        <SortHeader table={asTable(containerTable)} column="name" label="Container" text class="justify-self-start" />
                        <SortHeader table={asTable(containerTable)} column="server" label="Server" text class="justify-self-start" />
                        {#each containerColumns as [column, label] (column)}
                            <SortHeader table={asTable(containerTable)} {column} {label} class="justify-self-end"
                                title={column === 'cpu' ? 'Sort by CPU. 100% means one CPU core is fully busy, so a container can go above 100%.' : null} />
                        {/each}
                    </div>
                    <div class="flex flex-col">
                        {#each containerTable.shown as row (row.key)}
                            <div class="data-table-row fleet-containers-table-grid border-t border-neutral-200 dark:border-white/[0.07]">
                                <div class="self-center text-center text-[12px] tabular-nums text-neutral-400 dark:text-fg-faint">{current.topContainers.indexOf(row) + 1}</div>
                                <div class="flex min-w-0 flex-col">
                                    {#if row.link}
                                        <AppLink href={row.link} class="truncate text-[13px] font-medium text-black hover:underline dark:text-fg">{row.name}</AppLink>
                                    {:else}
                                        <span class="truncate text-[13px] font-medium text-black dark:text-fg">{row.name}</span>
                                    {/if}
                                    {#if row.image}
                                        <span class="truncate font-mono text-[11px] text-neutral-400 dark:text-fg-faint">{row.image}</span>
                                    {/if}
                                </div>
                                <div class="min-w-0 self-center truncate text-[12px] text-neutral-500 dark:text-fg-dim">{row.server}</div>
                                {#each row.cells as cell (cell.key)}
                                    <div class="flex items-center justify-end gap-2.5 self-center">
                                        <div class="hidden h-1.5 w-10 shrink-0 overflow-hidden rounded-full bg-neutral-100 xl:block dark:bg-white/[0.06]" title="{cell.pct}% of the busiest">
                                            <div class="h-full rounded-full bg-[var(--chart-status-3xx)] transition-[width] duration-700 ease-out" style="width: {cell.pct}%"></div>
                                        </div>
                                        <span class="whitespace-nowrap text-right text-[13px] tabular-nums text-black dark:text-fg">{cell.text}</span>
                                    </div>
                                {/each}
                            </div>
                        {/each}
                    </div>
                </div>
            {/if}
        </SettingsSection>
    {/if}
</div>
