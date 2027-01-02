<script lang="ts">
    // livewire/fleet/backups.blade.php (Web\Fleet\BackupsController): the dashboard Backups tab. Which databases and
    // storages of the team have backups, and whether they work, most urgent first, with the search, the status,
    // server, and project filters, and the pages.
    import type { DashboardTab } from '@/components/dashboard/DashboardTabs.svelte';
    import FleetHeading from '@/components/fleet/FleetHeading.svelte';
    import FleetTable, { type FleetFilterGroup } from '@/components/fleet/FleetTable.svelte';
    import { FleetList, type FleetListState, type FleetListing } from '@/components/fleet/list.svelte';
    import ResourceLogo, { type ResourceLogoData } from '@/components/resource/ResourceLogo.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import { visit } from '@/lib/shell.svelte';

    type Option = { value: string; label: string };
    type ListState = FleetListState & { servers: string[]; projects: string[]; statuses: string[] };
    type Row = {
        key: string;
        name: string;
        logo: ResourceLogoData | null;
        icon: string;
        url: string | null;
        place: string;
        server: string | null;
        statusLabel: string;
        badgeType: StatusBadgeType;
        notCovered: boolean;
        running: boolean;
        lastSuccess: { human: string; title: string } | null;
        schedules: number;
        enabledSchedules: number;
        destination: string;
    };
    type Listing = FleetListing<ListState> & {
        statusOptions: { value: string; label: string; badgeType: StatusBadgeType; count: number }[];
        serverOptions: Option[];
        projectOptions: Option[];
        hasFilters: boolean;
        hasResources: boolean;
        rows: Row[];
    };

    let { dashboardTabs, listing, urls }: {
        dashboardTabs: DashboardTab[];
        listing: Listing;
        urls: { data: string };
    } = $props();

    // svelte-ignore state_referenced_locally (the render of mount(); each answer replaces it)
    const list = new FleetList<ListState, Listing>(listing, urls.data, ['statuses']);
    const data = $derived(list.data);
    const filterGroups = $derived<FleetFilterGroup[]>([
        { label: 'Status', filter: 'statuses', options: data.statusOptions },
        { label: 'Server', filter: 'servers', options: data.serverOptions, names: true },
        { label: 'Project', filter: 'projects', options: data.projectOptions, names: true },
    ]);

    const muted = 'text-[11px] text-neutral-500 dark:text-fg-faint';
    const secondary = 'truncate text-[11px] text-neutral-600 dark:text-fg-dim';
    const link = 'text-[12px] font-medium text-neutral-800 underline decoration-neutral-400/40 underline-offset-4 transition-colors hover:text-neutral-950 hover:decoration-current dark:text-fg dark:decoration-white/25 dark:hover:decoration-current';
</script>

<div class="flex w-full min-w-0 flex-col gap-6">
    <FleetHeading tabs={dashboardTabs} active="backups" title="Backups"
        description="Which databases and storages of your team have backups, and whether they work." />

    <FleetTable {list} searchPlaceholder="Search by name" {filterGroups} pageSizeKey="coolify.page-size.backups-fleet">
        {#if data.rows.length === 0}
            {#if !data.hasResources}
                <Empty size="sm" iconName="database" title="Nothing to back up yet"
                    description="Databases of your team and storages with a backup schedule show here." />
            {:else if data.hasFilters}
                <Empty size="sm" title="No matching backups" description="Try other filters, or reset them." />
            {/if}
        {:else}
            <div class="data-table">
                <div class="data-table-header backups-fleet-grid">
                    <span>Resource</span>
                    <span class="backups-fleet-secondary">Server</span>
                    <span>Status</span>
                    <span class="backups-fleet-tertiary">Last success</span>
                    <span class="backups-fleet-secondary">Destination</span>
                    <span class="backups-fleet-secondary">Schedules</span>
                    <span class="backups-fleet-tertiary">Action</span>
                </div>
                {#each data.rows as row (row.key)}
                    <div class="data-table-row backups-fleet-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                        <div class="flex min-w-0 items-center gap-2">
                            <span class="flex size-5 shrink-0 items-center justify-center overflow-hidden rounded text-neutral-500 dark:text-fg-dim">
                                <ResourceLogo logo={row.logo} icon={row.icon} iconClass="size-3.5" />
                            </span>
                            <div class="min-w-0">
                                {#if row.url}
                                    <a href={row.url} use:visit
                                        class="block min-w-0 truncate text-[12px] font-medium text-neutral-950 hover:underline dark:text-fg"
                                        title={row.name}>{row.name}</a>
                                {:else}
                                    <span class="block min-w-0 truncate text-[12px] font-medium text-neutral-950 dark:text-fg"
                                        title={row.name}>{row.name}</span>
                                {/if}
                                <span class="block truncate {muted}" title={row.place}>{row.place}</span>
                            </div>
                        </div>

                        <span class="backups-fleet-secondary {secondary}" title={row.server ?? ''}>{row.server ?? ''}</span>

                        <div class="flex min-w-0 flex-col items-start justify-center gap-0.5">
                            <StatusBadge type={row.badgeType} label={row.statusLabel} />
                            {#if row.running}
                                <span class={muted}>Running now</span>
                            {/if}
                        </div>

                        <span class="backups-fleet-tertiary {muted}" title={row.lastSuccess?.title}>
                            {#if row.lastSuccess}
                                {row.lastSuccess.human}
                            {:else if row.schedules > 0}
                                Never
                            {:else}
                                -
                            {/if}
                        </span>

                        <span class="backups-fleet-secondary {secondary}">{row.destination}</span>

                        <span class="backups-fleet-secondary {secondary} tabular-nums"
                            title="{row.enabledSchedules} of {row.schedules} enabled">{row.enabledSchedules}/{row.schedules}</span>

                        <span class="backups-fleet-tertiary min-w-0">
                            {#if row.url}
                                <a href={row.url} use:visit class={link}>{row.notCovered ? 'Add schedule' : 'Open'}</a>
                            {/if}
                        </span>
                    </div>
                {/each}
            </div>
        {/if}

        {#snippet footer()}
            <div class="border-t border-neutral-200 px-4 py-2.5 text-[12px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                Volumes and directories show here only when they have a backup schedule.
            </div>
        {/snippet}
    </FleetTable>
</div>
