<script lang="ts">
    // livewire/fleet/usage.blade.php (Web\Fleet\UsageController, App\Services\Dashboard\FleetUsageRows): the Usage
    // tab of the dashboard. The first render has the stored values only; the page then reads the live values once
    // (wire:init="loadLive"). The page has every row of the team and applies the search and status filter itself.
    import DashboardTabs, { type DashboardTab } from '@/components/dashboard/DashboardTabs.svelte';
    import { requestJson } from '@/components/server/api';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Helper from '@/components/ui/Helper.svelte';
    import TableFilter from '@/components/ui/table/Filter.svelte';
    import TableSearch from '@/components/ui/table/Search.svelte';
    import TableToolbar from '@/components/ui/table/Toolbar.svelte';

    type Metric = { value: number | null; peak: number | null; text: string | null; detail: string | null; tooltip: string | null };
    type Row = {
        uuid: string;
        name: string;
        ip: string;
        status: string;
        href: string;
        state: { type: 'success' | 'warning' | 'error'; label: string; connected: boolean };
        metrics: boolean;
        pending: boolean;
        cpu: Metric;
        memory: Metric;
        disk: { percent: number; text: string; threshold: number; tooltip: string | null; detail: string } | null;
        load: { text: string; over: boolean; tooltip: string } | null;
        action: { label: string; href: string } | null;
    };
    type UsageState = { hasServers: boolean; rows: Row[] };
    type Option = { value: string; label: string };

    let { dashboardTabs, usage, filters, statusOptions, urls }: {
        dashboardTabs: DashboardTab[];
        usage: UsageState;
        filters: { search: string; statuses: string[] };
        statusOptions: Option[];
        urls: { live: string };
    } = $props();

    // svelte-ignore state_referenced_locally (the render of mount(); the live read replaces it)
    let data = $state<UsageState>(usage);
    // svelte-ignore state_referenced_locally
    let searchText = $state(filters.search);
    // svelte-ignore state_referenced_locally
    let statuses = $state<string[]>([...filters.statuses]);

    $effect(() => {
        let cancelled = false;
        requestJson<UsageState>(urls.live).then((next) => {
            if (next && !cancelled) {
                data = next;
            }
        });
        return () => {
            cancelled = true;
        };
    });

    const needle = $derived(searchText.trim().toLowerCase());
    const inSearch = $derived(data.rows.filter((row) => needle === '' || row.name.toLowerCase().includes(needle) || row.ip.toLowerCase().includes(needle)));
    const rows = $derived(statuses.length === 0 ? inSearch : inSearch.filter((row) => statuses.includes(row.status)));
    const statusCounts = $derived(inSearch.reduce<Record<string, number>>((counts, row) => ({ ...counts, [row.status]: (counts[row.status] ?? 0) + 1 }), {}));

    // The #[Url] properties of the Livewire component: ?search= (not when empty) and ?statuses[0]=...
    $effect(() => {
        const query = new URLSearchParams();
        if (searchText !== '') {
            query.set('search', searchText);
        }
        statuses.forEach((status, index) => query.set(`statuses[${index}]`, status));
        for (const [key, value] of new URLSearchParams(window.location.search)) {
            if (key !== 'search' && !key.startsWith('statuses')) {
                query.append(key, value);
            }
        }
        const string = query.toString();
        window.history.replaceState(window.history.state, '', `${window.location.pathname}${string ? `?${string}` : ''}`);
    });

    function toggleStatus(status: string): void {
        statuses = statuses.includes(status) ? statuses.filter((item) => item !== status) : [...statuses, status];
    }

    const groupLabel = 'px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint';
    const muted = 'text-[11px] text-neutral-500 dark:text-fg-faint';
    const link = 'text-[12px] font-medium text-neutral-800 underline decoration-neutral-400/40 underline-offset-4 transition-colors hover:text-neutral-950 hover:decoration-current dark:text-fg dark:decoration-white/25 dark:hover:decoration-current';
    const dot = { success: 'bg-emerald-500', warning: 'bg-orange-500 dark:bg-warning', error: 'bg-red-500 dark:bg-red-400' };
    const checkboxClass = (selected: boolean): string => selected
        ? 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white'
        : 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]';
    // Neutral below 70%, warning up to the error level, error from it.
    const barColor = (percent: number, errorAt: number): string => percent >= errorAt
        ? 'bg-red-500 dark:bg-red-400'
        : percent >= 70 ? 'bg-orange-400 dark:bg-warning' : 'bg-neutral-400 dark:bg-white/40';
    const clamp = (value: number, min: number): number => Math.min(100, Math.max(min, value));
</script>

{#snippet skeleton()}
    <span class="block h-1.5 w-full max-w-24 animate-pulse rounded-full bg-neutral-200 dark:bg-white/[0.08]" aria-label="Loading"></span>
{/snippet}

{#snippet metricCell(row: Row, metric: Metric, label: string)}
    <div class="flex min-w-0 flex-col justify-center gap-1">
        <span class="text-[12px] font-medium md:hidden">{label}</span>
        {#if !row.metrics}
            <span class={muted}>{row.state.connected ? 'Metrics off' : '-'}</span>
        {:else if metric.value === null}
            {#if row.pending}
                {@render skeleton()}
            {:else}
                <span class={muted}>No data</span>
            {/if}
        {:else}
            <div class="flex items-center gap-2" data-tooltip={metric.tooltip}>
                <span class="relative h-1.5 w-full max-w-24 overflow-hidden rounded-full bg-neutral-100 dark:bg-white/[0.06]">
                    <span class="block h-full rounded-full {barColor(metric.value, 90)}" style:width="{clamp(metric.value, 0)}%"></span>
                    {#if metric.peak !== null}
                        <span class="absolute inset-y-0 w-0.5 -translate-x-full bg-neutral-700 dark:bg-white/70"
                            style:left="{clamp(metric.peak, 2)}%" aria-hidden="true"></span>
                    {/if}
                </span>
                <span class="shrink-0 text-[12px] tabular-nums text-neutral-800 dark:text-fg">{metric.text}</span>
            </div>
            {#if metric.detail}
                <span class="truncate {muted} tabular-nums">{metric.detail}</span>
            {/if}
        {/if}
    </div>
{/snippet}

<div class="flex w-full min-w-0 flex-col gap-6">
    <DashboardTabs tabs={dashboardTabs} active="usage" />

    <div class="min-w-0">
        <div class="flex items-center gap-2">
            <h1 class="min-w-0 text-[24px]! leading-7! font-semibold! tracking-tight!">Usage</h1>
            <Helper label="About usage data" helper="CPU and memory over the last hour, from the last Sentinel report. Coolify reads them now from servers with an older Sentinel. Live values are on the Metrics page." />
        </div>
        <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
            CPU, memory, disk, and load of each server of your team.
        </p>
    </div>

    <div class="min-w-0 overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
        {#if data.hasServers}
            <TableToolbar class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                {#snippet search()}
                    <TableSearch placeholder="Search by name or IP" bind:value={searchText} />
                {/snippet}

                <TableFilter activeCount={statuses.length} onreset={() => { statuses = []; }}>
                    {#snippet children()}
                        <span class={groupLabel}>Status</span>
                        {#each statusOptions as option (option.value)}
                            {@const selected = statuses.includes(option.value)}
                            <button type="button" class="listbox-option" role="option" aria-selected={selected ? 'true' : 'false'}
                                onclick={() => toggleStatus(option.value)}>
                                <span class="truncate">{option.label}</span>
                                <span class="flex shrink-0 items-center gap-2">
                                    <span class="text-[11px] tabular-nums text-neutral-500 dark:text-fg-faint">{(statusCounts[option.value] ?? 0).toLocaleString('en-US')}</span>
                                    <span class={checkboxClass(selected)}>
                                        {#if selected}
                                            <svg class="size-3" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                                <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
                                            </svg>
                                        {/if}
                                    </span>
                                </span>
                            </button>
                        {/each}
                    {/snippet}
                </TableFilter>
            </TableToolbar>
        {/if}

        {#if !data.hasServers}
            <Empty size="sm" iconName="servers" title="No servers yet"
                description="Servers of your team show here with their CPU, memory, and disk usage." />
        {:else if rows.length === 0}
            <Empty size="sm" title="No matching servers" description="Try other filters, or reset them." />
        {:else}
            <div class="data-table">
                <div class="data-table-header usage-fleet-grid">
                    <span>Server</span>
                    <span>CPU <span class="font-normal">(1 h avg)</span></span>
                    <span>Memory</span>
                    <span>Disk</span>
                    <span class="usage-fleet-secondary">Load</span>
                    <span class="usage-fleet-tertiary">Action</span>
                </div>
                {#each rows as row (row.uuid)}
                    <div class="data-table-row usage-fleet-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                        <div class="flex min-w-0 items-center gap-2">
                            <span class="size-2 shrink-0 rounded-full {dot[row.state.type]}"
                                data-tooltip={row.state.label} aria-label="Server status: {row.state.label}"></span>
                            <div class="min-w-0">
                                <AppLink href={row.href}
                                    class="block min-w-0 wrap-anywhere text-[12px] md:truncate font-medium text-neutral-950 hover:underline dark:text-fg"
                                    title={row.name}>{row.name}</AppLink>
                                <span class="block truncate {muted}">{row.state.label}</span>
                            </div>
                        </div>

                        <!-- CPU (average of the last hour) and memory (now), each with the peak of the last hour -->
                        {@render metricCell(row, row.cpu, 'CPU')}
                        {@render metricCell(row, row.memory, 'Memory')}

                        <div class="flex min-w-0 flex-col justify-center gap-1">
                            <span class="text-[12px] font-medium md:hidden">Disk</span>
                            {#if row.disk === null}
                                {#if row.pending}
                                    {@render skeleton()}
                                {:else}
                                    <span class={muted}>-</span>
                                {/if}
                            {:else}
                                <div class="flex items-center gap-2" data-tooltip={row.disk.tooltip}>
                                    <span class="h-1.5 w-full max-w-24 overflow-hidden rounded-full bg-neutral-100 dark:bg-white/[0.06]">
                                        <span class="block h-full rounded-full {barColor(row.disk.percent, row.disk.threshold)}"
                                            style:width="{clamp(row.disk.percent, 0)}%"></span>
                                    </span>
                                    <span class="shrink-0 text-[12px] tabular-nums text-neutral-800 dark:text-fg">{row.disk.text}</span>
                                </div>
                                <span class="truncate {muted}">{row.disk.detail}</span>
                            {/if}
                        </div>

                        <span class="usage-fleet-secondary min-w-0 truncate text-[12px] tabular-nums {row.load?.over ? 'font-medium text-orange-600 dark:text-warning' : 'text-neutral-600 dark:text-fg-dim'}"
                            data-tooltip={row.load?.tooltip}>
                            {#if row.load}
                                {row.load.text}
                            {:else if row.metrics && row.pending}
                                {@render skeleton()}
                            {:else}
                                -
                            {/if}
                        </span>

                        <span class="usage-fleet-tertiary min-w-0">
                            {#if row.action}
                                <AppLink href={row.action.href} class={link}>{row.action.label}</AppLink>
                            {/if}
                        </span>
                    </div>
                {/each}
            </div>
        {/if}
    </div>
</div>
