<script lang="ts">
    // livewire/fleet/security.blade.php (Web\Fleet\SecurityController): the dashboard Security tab. The security
    // findings of the servers, resources, and team, most severe first, with the search, the severity and category
    // filters, and the pages.
    import type { DashboardTab } from '@/components/dashboard/DashboardTabs.svelte';
    import FleetHeading from '@/components/fleet/FleetHeading.svelte';
    import FleetTable, { type FleetFilterGroup } from '@/components/fleet/FleetTable.svelte';
    import { FleetList, type FleetListState, type FleetListing } from '@/components/fleet/list.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import { visit } from '@/lib/shell.svelte';

    type ListState = FleetListState & { severities: string[]; categories: string[] };
    type Row = {
        key: string;
        severity: string;
        severityLabel: string;
        badgeType: StatusBadgeType;
        title: string;
        detail: string | null;
        subject: string;
        subjectUrl: string | null;
        category: string;
        actionLabel: string;
        actionUrl: string | null;
    };
    type Listing = FleetListing<ListState> & {
        severityOptions: { value: string; label: string; badgeType: StatusBadgeType; count: number }[];
        categoryOptions: { value: string; label: string }[];
        hasFilters: boolean;
        hasFindings: boolean;
        rows: Row[];
    };

    let { dashboardTabs, listing, urls }: {
        dashboardTabs: DashboardTab[];
        listing: Listing;
        urls: { data: string };
    } = $props();

    // svelte-ignore state_referenced_locally (the render of mount(); each answer replaces it)
    const list = new FleetList<ListState, Listing>(listing, urls.data, ['severities', 'categories']);
    const data = $derived(list.data);
    const filterGroups = $derived<FleetFilterGroup[]>([
        { label: 'Severity', filter: 'severities', options: data.severityOptions },
        { label: 'Category', filter: 'categories', options: data.categoryOptions },
    ]);

    const muted = 'text-[11px] text-neutral-500 dark:text-fg-faint';
    const secondary = 'truncate text-[11px] text-neutral-600 dark:text-fg-dim';
    const link = 'text-[12px] font-medium text-neutral-800 underline decoration-neutral-400/40 underline-offset-4 transition-colors hover:text-neutral-950 hover:decoration-current dark:text-fg dark:decoration-white/25 dark:hover:decoration-current';
</script>

<div class="flex w-full min-w-0 flex-col gap-6">
    <FleetHeading tabs={dashboardTabs} active="security" title="Security"
        description="What to fix on your servers, resources, and team, most severe first." />

    <FleetTable {list} searchPlaceholder="Search findings" {filterGroups} pageSizeKey="coolify.page-size.security-fleet">
        {#if data.rows.length === 0}
            {#if !data.hasFindings}
                <Empty size="sm" iconName="check-circle" title="No findings"
                    description="Your servers, resources, and team pass every security check." />
            {:else if data.hasFilters}
                <Empty size="sm" title="No matching findings" description="Try other filters, or reset them." />
            {/if}
        {:else}
            <div class="data-table">
                <div class="data-table-header security-fleet-grid">
                    <span>Severity</span>
                    <span>Finding</span>
                    <span class="security-fleet-tertiary">Subject</span>
                    <span class="security-fleet-secondary">Category</span>
                    <span class="security-fleet-tertiary">Action</span>
                </div>
                {#each data.rows as finding (finding.key)}
                    <div class="data-table-row security-fleet-grid relative border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                        <div class="flex min-w-0 items-center">
                            <StatusBadge type={finding.badgeType} label={finding.severityLabel} />
                        </div>

                        <div class="min-w-0">
                            <span class="block min-w-0 wrap-anywhere text-[12px] font-medium text-neutral-950 sm:truncate dark:text-fg"
                                title={finding.title}>{finding.title}</span>
                            {#if finding.detail}
                                <span class="block truncate {muted}" title={finding.detail}>{finding.detail}</span>
                            {/if}
                        </div>

                        <span class="security-fleet-tertiary min-w-0">
                            {#if finding.subjectUrl}
                                <a href={finding.subjectUrl} use:visit
                                    class="relative z-10 block min-w-0 truncate text-[12px] text-neutral-800 hover:underline dark:text-fg-dim"
                                    title={finding.subject}>{finding.subject}</a>
                            {:else}
                                <span class="block {secondary}" title={finding.subject}>{finding.subject}</span>
                            {/if}
                        </span>

                        <span class="security-fleet-secondary {secondary}">{finding.category}</span>

                        <span class="security-fleet-action min-w-0">
                            {#if finding.actionUrl}
                                <a href={finding.actionUrl} use:visit class="{link} after:absolute after:inset-0"
                                    aria-label="{finding.title} — {finding.subject}">
                                    <span>{finding.actionLabel}</span>
                                </a>
                            {/if}
                        </span>
                    </div>
                {/each}
            </div>
        {/if}
    </FleetTable>
</div>
