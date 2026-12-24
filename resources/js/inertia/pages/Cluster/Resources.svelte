<script lang="ts" module>
    import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

    /** App\Support\ClusterPageData::resources(). */
    export type ClusterResource = {
        uuid: string;
        name: string;
        href: string | null;
        image: string | null;
        project: string | null;
        environment: string | null;
        servers: string[];
        domains: string[];
        status: string;
        statusType: StatusBadgeType;
    };
</script>

<script lang="ts">
    // livewire/node-cluster/sections/resources.blade.php. The server searches; the search text is also the `search`
    // parameter of the URL, so a poll keeps it.
    import { page } from '@inertiajs/svelte';
    import { onDestroy } from 'svelte';
    import ClusterLayout from '@/components/cluster/ClusterLayout.svelte';
    import type { ClusterPageProps } from '@/components/cluster/types';
    import { visitWithQuery } from '@/components/team/queryVisit';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { visit } from '@/lib/shell.svelte';

    let { clusterLayout, data }: ClusterPageProps & { data: { resources: ClusterResource[]; resourcesTotal: number } } = $props();

    let search = $state(new URL(page.url, window.location.origin).searchParams.get('search') ?? '');
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    onDestroy(() => clearTimeout(searchTimer));

    function searchLater(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => visitWithQuery({ search }, { search: '' }, ['data', 'clusterLayout']), 300);
    }

    const gridClasses = 'grid grid-cols-[minmax(0,1fr)_auto] gap-3 px-4 md:min-w-[760px] md:grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1.2fr)_8rem]';
</script>

<ClusterLayout {clusterLayout} activeMenu="resources">
    <SettingsSection id="node-cluster-resources-section" title="Resources" flush helper="Applications that run on the servers of this cluster.">
        {#if data.resourcesTotal > 0}
            <div class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                <div class="relative w-full max-w-sm">
                    <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input bind:value={search} oninput={searchLater} type="search" placeholder="Search by name, project, server, or domain" aria-label="Search resources"
                        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-3! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint" />
                </div>
            </div>
        {/if}

        {#if data.resources.length > 0}
            <div class="overflow-x-auto">
                <div class="{gridClasses} border-b border-neutral-200 bg-neutral-50 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <div>Name</div>
                    <div class="hidden md:block">Project</div>
                    <div class="hidden md:block">Servers</div>
                    <div class="hidden md:block">Domains</div>
                    <div>Status</div>
                </div>
                {#each data.resources as resource (resource.uuid)}
                    <div class="{gridClasses} min-h-14 items-center border-b border-neutral-200 py-2.5 text-[12px] last:border-b-0 dark:border-white/[0.07]">
                        <div class="min-w-0">
                            {#if resource.href}
                                <a href={resource.href} use:visit class="block truncate text-[13px] font-semibold text-black hover:underline dark:text-fg">{resource.name}</a>
                            {:else}
                                <span class="block truncate text-[13px] font-semibold text-black dark:text-fg">{resource.name}</span>
                            {/if}
                            <p class="truncate font-mono text-[11px] text-neutral-500 dark:text-fg-faint">{resource.image ?? '-'}</p>
                        </div>
                        <div class="hidden min-w-0 md:block">
                            <p class="truncate text-neutral-700 dark:text-fg">{resource.project ?? '-'}</p>
                            <p class="truncate text-[11px] text-neutral-500 dark:text-fg-faint">{resource.environment}</p>
                        </div>
                        <div class="hidden min-w-0 text-neutral-600 md:block dark:text-fg-dim">
                            {#each resource.servers as serverName, index (index)}
                                <p class="truncate">{serverName}</p>
                            {:else}
                                <p>-</p>
                            {/each}
                        </div>
                        <div class="hidden min-w-0 md:block">
                            {#each resource.domains as domain, index (index)}
                                <a href="http://{domain}" target="_blank" rel="noopener noreferrer" class="block truncate text-neutral-600 hover:underline dark:text-fg-dim">{domain}</a>
                            {:else}
                                <p class="text-neutral-400 dark:text-fg-faint">-</p>
                            {/each}
                        </div>
                        <div>
                            <StatusBadge status={resource.status} type={resource.statusType} />
                        </div>
                    </div>
                {/each}
            </div>
        {:else}
            <div class="p-6">
                <Empty size="sm" title={data.resourcesTotal > 0 ? 'No matching resources' : 'No resources yet'}
                    description={data.resourcesTotal > 0 ? 'Try another search or clear it.' : 'Applications appear here after you deploy them to this cluster.'}
                    iconName="projects" />
            </div>
        {/if}
    </SettingsSection>
</ClusterLayout>
