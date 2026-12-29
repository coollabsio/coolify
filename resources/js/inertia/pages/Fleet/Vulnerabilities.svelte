<script lang="ts">
    // livewire/image-scan/fleet-vulnerabilities.blade.php (Web\ImageScan\FleetVulnerabilitiesController): the
    // Vulnerabilities tab of the dashboard. The resources of the team with their stored security status, or the matches of a search by
    // vulnerability ID or package, with the status, server, and project filters, the export, and the pages.
    import type { DashboardTab } from '@/components/dashboard/DashboardTabs.svelte';
    import FleetHeading from '@/components/fleet/FleetHeading.svelte';
    import FleetTable, { type FleetFilterGroup } from '@/components/fleet/FleetTable.svelte';
    import { FleetList, type FleetListState, type FleetListing } from '@/components/fleet/list.svelte';
    import ExportMenu from '@/components/image-scan/ExportMenu.svelte';
    import SeverityBadge from '@/components/image-scan/SeverityBadge.svelte';
    import ResourceLogo, { type ResourceLogoData } from '@/components/resource/ResourceLogo.svelte';
    import { listenTeamEvent } from '@/components/server/api';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import { visit } from '@/lib/shell.svelte';

    type Option = { value: string; label: string };
    type ListState = FleetListState & { servers: string[]; projects: string[]; statuses: string[]; showNotChecked: boolean };
    type Row = {
        key: string;
        name: string;
        logo: ResourceLogoData | null;
        icon: string;
        link: string | null;
        place: string;
        statusLabel: string;
        badgeType: StatusBadgeType | null;
        imagesLine: string | null;
        action: { text: string; link: boolean; muted: boolean } | null;
        match: { severity: string; id: string; package: string; version: string; more: number; stateLabel: string; fixedIn: string | null } | null;
        server: string | null;
        checkedAt: { human: string; title: string } | null;
    };
    type Fleet = FleetListing<ListState> & {
        shownCount: number;
        searching: boolean;
        notScannedLine: string | null;
        notCheckedToggle: string | null;
        hidesNotChecked: boolean;
        searchCapped: boolean;
        maxDecodedScans: number;
        serversNotScanning: number;
        serverOptions: Option[];
        projectOptions: Option[];
        statusOptions: (Option & { count: number })[];
        hasFilters: boolean;
        hasResources: boolean;
        rows: Row[];
    };

    let { fleet, teamId, urls, dashboardTabs }: {
        fleet: Fleet;
        dashboardTabs: DashboardTab[];
        teamId: number;
        urls: { data: string; export: string; servers: string };
    } = $props();

    // svelte-ignore state_referenced_locally (the render of mount(); each answer replaces it)
    const list = new FleetList<ListState, Fleet>(fleet, urls.data, ['statuses', 'showNotChecked']);
    const data = $derived(list.data);
    const filterGroups = $derived<FleetFilterGroup[]>([
        { label: 'Status', filter: 'statuses', options: data.statusOptions },
        { label: 'Server', filter: 'servers', options: data.serverOptions, names: true },
        { label: 'Project', filter: 'projects', options: data.projectOptions, names: true },
    ]);

    // scanUpdated(): a final scan result reloads the list, at most once per RELOAD_INTERVAL (10 s); the results of the
    // interval load once it ends.
    let reloadedAt = 0;
    let pendingTimer: ReturnType<typeof setTimeout> | null = null;
    $effect(() => {
        const stop = listenTeamEvent(teamId, 'ImageScanUpdated', (event) => {
            if (event.final === false) {
                return;
            }
            const now = Date.now();
            if (now - reloadedAt < 10_000) {
                pendingTimer ??= setTimeout(() => {
                    pendingTimer = null;
                    reloadedAt = Date.now();
                    void list.load(true);
                }, 10_000);
                return;
            }
            reloadedAt = now;
            void list.load(true);
        });
        return () => {
            stop();
            if (pendingTimer) {
                clearTimeout(pendingTimer);
            }
        };
    });

    // The dismissed "servers do not scan images" callout, per team and count (localStorage, like the Blade page).
    const serversKey = $derived(`coolify.image-scan.servers-not-scanning-dismissed.${teamId}.${data.serversNotScanning}`);
    let dismissed = $state<Record<string, boolean>>({});
    const calloutHidden = $derived(dismissed[serversKey] ?? localStorage.getItem(serversKey) === '1');

    const muted = 'text-[11px] text-neutral-500 dark:text-fg-faint';
    const secondary = 'truncate text-[11px] text-neutral-600 dark:text-fg-dim';
</script>

<div class="flex w-full min-w-0 flex-col gap-6">
    <FleetHeading tabs={dashboardTabs} active="vulnerabilities" title="Vulnerabilities"
        description="What each resource of your team needs, from its last image scan." />

    {#if data.serversNotScanning > 0 && !calloutHidden}
        <div>
            <Callout type="info" dismissible
                title={data.serversNotScanning === 1 ? '1 server does not scan images.' : `${data.serversNotScanning} servers do not scan images.`}
                onDismiss={() => { localStorage.setItem(serversKey, '1'); dismissed[serversKey] = true; }}>
                <a href={urls.servers} use:visit class="font-medium text-coollabs hover:underline dark:text-brand-light">Go to servers</a>
            </Callout>
        </div>
    {/if}

    <FleetTable {list} searchPlaceholder="Search by CVE, GHSA, or package" {filterGroups} pageSizeKey="coolify.page-size.image-scan-fleet">
        {#snippet actions()}
            <ExportMenu count={data.shownCount} noun="resource" withIds={false} exportUrl={urls.export}
                query={{ search: list.state.search, servers: list.state.servers, projects: list.state.projects, statuses: list.state.statuses, showNotChecked: list.state.showNotChecked }} />
        {/snippet}

        {#if data.rows.length === 0}
            {#if data.searching}
                <Empty size="sm" title="No scanned image has this vulnerability or package."
                    description="Check the ID, or search for the package name." />
            {:else if data.hasFilters}
                <Empty size="sm" title="No matching resources" description="Try other filters, or reset them." />
            {:else if !data.hasResources}
                <Empty size="sm" title="No resources yet" description="The resources of your team show here." />
            {:else if data.hidesNotChecked}
                <Empty size="sm" title="No resource was scanned yet"
                    description="Resources that were not scanned are hidden. Coolify scans an image when it deploys or starts it on a server that scans images." />
            {/if}
        {:else}
            <div class="data-table">
                <div class="data-table-header image-scan-fleet-grid">
                    <span>Resource</span>
                    <span>{data.searching ? 'Match' : 'Status'}</span>
                    <span class="image-scan-fleet-action">{data.searching ? 'State' : 'Action'}</span>
                    <span class="image-scan-secondary">Server</span>
                    <span class="image-scan-secondary image-scan-fleet-tertiary">Checked</span>
                </div>
                {#each data.rows as entry (entry.key)}
                    <div class="data-table-row image-scan-fleet-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                        <div class="flex min-w-0 items-center gap-2">
                            <span class="flex size-5 shrink-0 items-center justify-center overflow-hidden rounded text-neutral-500 dark:text-fg-dim">
                                <ResourceLogo logo={entry.logo} icon={entry.icon} iconClass="size-3.5" />
                            </span>
                            <div class="min-w-0">
                                <div class="flex min-w-0 items-center gap-1.5">
                                    {#if entry.link}
                                        <a href={entry.link} use:visit
                                            class="block min-w-0 truncate text-[12px] font-medium text-neutral-950 hover:underline dark:text-fg"
                                            title={entry.name}>{entry.name}</a>
                                    {:else}
                                        <span class="block min-w-0 truncate text-[12px] font-medium text-neutral-950 dark:text-fg">{entry.name}</span>
                                    {/if}
                                    {#if data.searching && entry.badgeType !== null}
                                        <StatusBadge type={entry.badgeType} label={entry.statusLabel} class="h-5! px-1.5! text-[10px]!" />
                                    {/if}
                                </div>
                                <span class="block truncate {muted}" title={entry.place}>{entry.place}</span>
                            </div>
                        </div>

                        {#if data.searching && entry.match}
                            <div class="flex min-w-0 flex-wrap items-center gap-1.5">
                                <SeverityBadge severity={entry.match.severity} />
                                <span class="min-w-0 truncate font-mono text-[11px] text-neutral-700 dark:text-fg"
                                    title="{entry.match.id} {entry.match.package} {entry.match.version}">{entry.match.id} · {entry.match.package} {entry.match.version}</span>
                                {#if entry.match.more > 0}
                                    <span class={muted}>+{entry.match.more.toLocaleString('en-US')} more</span>
                                {/if}
                            </div>
                            <span class="image-scan-fleet-action text-[12px] text-neutral-700 dark:text-fg">
                                {entry.match.stateLabel}{#if entry.match.fixedIn}<span class={muted}> → {entry.match.fixedIn}</span>{/if}
                            </span>
                        {:else}
                            <div class="flex min-w-0 flex-col items-start justify-center gap-0.5">
                                {#if entry.badgeType !== null}
                                    <StatusBadge type={entry.badgeType} label={entry.statusLabel} />
                                {:else}
                                    <span class={muted}>{entry.statusLabel}</span>
                                {/if}
                                {#if entry.imagesLine !== null}
                                    <span class="{muted} tabular-nums">{entry.imagesLine}</span>
                                {/if}
                            </div>
                            <div class="image-scan-fleet-action min-w-0">
                                {#if entry.action !== null}
                                    {@const actionClass = entry.action.muted ? 'text-[12px] text-neutral-500 dark:text-fg-faint' : 'text-[12px] text-neutral-800 dark:text-fg'}
                                    {#if entry.action.link && entry.link}
                                        <a href="{entry.link}#security-section" use:visit
                                            class="line-clamp-2 underline decoration-neutral-400/40 underline-offset-4 transition-colors hover:text-neutral-950 hover:decoration-current dark:decoration-white/25 dark:hover:text-fg dark:hover:decoration-current {actionClass}"
                                            title={entry.action.text}>{entry.action.text}</a>
                                    {:else}
                                        <span class="line-clamp-2 {actionClass}">{entry.action.text}</span>
                                    {/if}
                                {/if}
                            </div>
                        {/if}

                        <span class="image-scan-secondary {secondary}" title={entry.server ?? ''}>{entry.server ?? ''}</span>
                        <span class="image-scan-secondary image-scan-fleet-tertiary {muted}" title={entry.checkedAt?.title}>{entry.checkedAt?.human ?? ''}</span>
                    </div>
                {/each}
            </div>
        {/if}

        {#snippet footer()}
            {#if data.searchCapped}
                <div class="border-t border-neutral-200 px-4 py-2.5 text-[12px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                    Only the first {data.maxDecodedScans} images with a match were searched. Filter by server or project to see the rest.
                </div>
            {/if}
            {#if data.notScannedLine}
                <div class="border-t border-neutral-200 px-4 py-2.5 text-[12px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                    {data.notScannedLine}
                    {#if data.notCheckedToggle !== null}
                        <button type="button" onclick={() => { list.state.showNotChecked = !list.state.showNotChecked; list.reload(); }}
                            class="font-medium text-neutral-700 underline decoration-neutral-400/40 underline-offset-4 transition-colors hover:text-neutral-950 hover:decoration-current dark:text-fg-dim dark:decoration-white/25 dark:hover:text-fg">{data.notCheckedToggle}</button>
                    {/if}
                </div>
            {/if}
        {/snippet}
    </FleetTable>
</div>
