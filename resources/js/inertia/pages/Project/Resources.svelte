<script lang="ts" module>
    import type { ResourceLogoData } from '@/components/resource/ResourceLogo.svelte';
    import type { ImageScanMarkerData } from '@/components/resource/ImageScanMarker.svelte';

    /** ListEnvironmentResources::row() with the logo (EnvironmentResourcesController::rows()). */
    export type EnvironmentResource = {
        uuid: string;
        name: string;
        type: 'application' | 'database' | 'service' | 'cluster-application' | 'cluster-database' | 'cluster-stack';
        typeLabel: string;
        fqdn: string | null;
        description: string | null;
        status: string;
        restartLimitReached: boolean;
        restartCount: number;
        maxRestartCount: number;
        hrefLink: string;
        destination: { server: { name: string } };
        tags: { id: number; name: string }[];
        security: ImageScanMarkerData | null;
        /** A service whose one-click template has a newer version (TemplateUpdateChecker::showBadge()). */
        updateAvailable: boolean;
        /** A resource of the coolify.json that manages the environment. */
        managed: boolean;
        logo: ResourceLogoData | null;
        icon: string;
    };
</script>

<script lang="ts">
    // livewire/project/resource/index.blade.php (Livewire\Project\Resource\Index; App\Http\Controllers\Web\Project\
    // EnvironmentResourcesController): the resources of an environment as a table or a grid, with search, filters,
    // sort, and paging in the browser (the resourceIndex() Alpine component of the view). The statuses follow the
    // status events of the team (applications, services) and of the user (databases).
    import { page } from '@inertiajs/svelte';
    import CanvasViewToggle from '@/components/projects/CanvasViewToggle.svelte';
    import ConfigAttention from '@/components/project-config/Attention.svelte';
    import SyncBadge, { type ConfigSyncStatus } from '@/components/project-config/SyncBadge.svelte';
    import ResourceLogo from '@/components/resource/ResourceLogo.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import ClientPagination from '@/components/ui/ClientPagination.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import { getEcho } from '@/lib/echo';

    type ViewMode = 'table' | 'grid';
    type FilterKey = 'typeFilters' | 'tagFilters' | 'serverFilters' | 'statusFilters';
    type Option = { value: string; label: string };

    let props: {
        project: { uuid: string; name: string; url: string };
        environment: {
            uuid: string;
            name: string;
            editUrl: string | null;
            sharedVariablesUrl: string;
            createResourceUrl: string | null;
            listUrl: string;
            canvasUrl: string;
            /** ConfigSyncStatus::forEnvironment(), null without a coolify.json link. */
            configStatus: ConfigSyncStatus | null;
            /** null without read access on the environment. */
            configUrl: string | null;
        };
        resources: EnvironmentResource[];
        viewMode: ViewMode;
        listViewUrl: string;
        resourcesUrl: string;
    } = $props();
    const project = $derived(props.project);
    const environment = $derived(props.environment);

    // The rows of the page, replaced by the rows of a status refresh.
    // svelte-ignore state_referenced_locally
    let resources = $state<EnvironmentResource[]>(props.resources);
    // svelte-ignore state_referenced_locally
    let lastResources = props.resources;
    $effect.pre(() => {
        if (props.resources !== lastResources) {
            lastResources = props.resources;
            resources = props.resources;
        }
    });
    const isEmpty = $derived(resources.length === 0);

    let search = $state('');
    let filters = $state<Record<FilterKey, string[]>>({ typeFilters: [], tagFilters: [], serverFilters: [], statusFilters: [] });
    let sortBy = $state('name-asc');
    // svelte-ignore state_referenced_locally (the remembered view when the page opened)
    let viewMode = $state<ViewMode>(props.viewMode);
    let page_ = $state(1);
    let pageSize = $state(10);

    // Blade: x-model.debounce.150ms="search" x-on:input="page = 1".
    let searchInput = $state('');
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(event: Event & { currentTarget: HTMLInputElement }): void {
        const value = event.currentTarget.value;
        searchInput = value;
        page_ = 1;
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (search = value), 150);
    }
    function clearSearch(): void {
        clearTimeout(searchTimer);
        searchInput = '';
        search = '';
        page_ = 1;
    }
    $effect(() => () => clearTimeout(searchTimer));

    const serverName = (item: EnvironmentResource): string => item.destination?.server?.name || 'Unknown';

    function statusState(item: EnvironmentResource): string {
        if (item.restartLimitReached) {
            return 'restart-limit';
        }
        return String(item.status || 'unknown').split(':')[0].toLowerCase();
    }
    function statusLabel(item: EnvironmentResource): string {
        if (item.restartLimitReached) {
            return 'Restart limit reached';
        }
        const state = statusState(item);
        return state.charAt(0).toUpperCase() + state.slice(1);
    }
    function statusTitle(item: EnvironmentResource): string {
        if (item.restartLimitReached) {
            return `${item.restartCount}/${item.maxRestartCount} restarts. Container preserved.`;
        }
        return statusLabel(item);
    }
    function statusDotClass(item: EnvironmentResource): string {
        if (item.restartLimitReached) {
            return 'bg-warning';
        }
        const state = statusState(item);
        if (state === 'running') {
            return 'bg-emerald-500';
        }
        if (['starting', 'restarting', 'degraded'].includes(state)) {
            return 'bg-warning';
        }
        if (['exited', 'stopped', 'failed', 'server offline'].includes(state)) {
            return 'bg-red-500';
        }
        return 'bg-neutral-400 dark:bg-neutral-500';
    }
    const firstDomain = (fqdn: string): string => String(fqdn).split(',')[0].trim();
    const displayDomain = (fqdn: string | null): string => (fqdn ? firstDomain(fqdn).replace(/^https?:\/\//, '') : '');

    function uniqueOptions(options: Option[]): Option[] {
        return [...new Map(options.filter((option) => option.value).map((option) => [option.value, option])).values()]
            .sort((first, second) => first.label.localeCompare(second.label));
    }

    const filterGroups = $derived<{ key: FilterKey; label: string; options: Option[] }[]>([
        { key: 'typeFilters', label: 'Resource types', options: uniqueOptions(resources.map((item) => ({ value: item.type, label: item.typeLabel }))) },
        { key: 'tagFilters', label: 'Tags', options: uniqueOptions(resources.flatMap((item) => (item.tags || []).map((tag) => ({ value: tag.name, label: tag.name })))) },
        { key: 'serverFilters', label: 'Targets', options: uniqueOptions(resources.map((item) => ({ value: serverName(item), label: serverName(item) }))) },
        { key: 'statusFilters', label: 'Statuses', options: uniqueOptions(resources.map((item) => ({ value: statusState(item), label: statusLabel(item) }))) },
    ]);
    const activeFilterCount = $derived(filters.typeFilters.length + filters.tagFilters.length + filters.serverFilters.length + filters.statusFilters.length);
    const filterButtonText = $derived.by(() => {
        const selectedLabels = filterGroups.flatMap((group) => group.options
            .filter((option) => filters[group.key].includes(option.value))
            .map((option) => option.label));
        if (selectedLabels.length === 0) {
            return 'Filter';
        }
        if (selectedLabels.length === 1) {
            return selectedLabels[0];
        }
        return `${selectedLabels[0]} +${selectedLabels.length - 1}`;
    });

    function toggleFilter(group: FilterKey, value: string): void {
        filters[group] = filters[group].includes(value) ? filters[group].filter((selected) => selected !== value) : [...filters[group], value];
        page_ = 1;
    }
    function clearFilters(): void {
        filters = { typeFilters: [], tagFilters: [], serverFilters: [], statusFilters: [] };
        page_ = 1;
    }

    const sortOptions: Option[] = [
        { value: 'name-asc', label: 'Name A–Z' },
        { value: 'name-desc', label: 'Name Z–A' },
        { value: 'type-asc', label: 'Resource type' },
        { value: 'status-asc', label: 'Status' },
    ];
    const sortValues: Record<string, (item: EnvironmentResource) => string> = {
        name: (item) => item.name,
        type: (item) => item.typeLabel,
        status: (item) => statusLabel(item),
        domain: (item) => displayDomain(item.fqdn) || '',
        server: (item) => serverName(item),
    };

    const filteredResources = $derived.by(() => {
        const query = search.trim().toLowerCase();
        const items = resources.filter((item) => {
            const matchesType = filters.typeFilters.length === 0 || filters.typeFilters.includes(item.type);
            const matchesTags = filters.tagFilters.length === 0 || (item.tags || []).some((tag) => filters.tagFilters.includes(tag.name));
            const matchesServer = filters.serverFilters.length === 0 || filters.serverFilters.includes(serverName(item));
            const matchesStatus = filters.statusFilters.length === 0 || filters.statusFilters.includes(statusState(item));
            const searchable = [
                item.name,
                item.fqdn,
                item.description,
                item.typeLabel,
                item.status,
                item.destination?.server?.name,
                ...(item.tags || []).map((tag) => tag.name),
            ].filter(Boolean).join(' ').toLowerCase();

            return matchesType && matchesTags && matchesServer && matchesStatus && (!query || searchable.includes(query));
        });

        const [column, direction] = sortBy.split('-');
        const sortValue = sortValues[column] || sortValues.name;
        const order = direction === 'desc' ? -1 : 1;

        return items.sort((first, second) => order * (sortValue(first).localeCompare(sortValue(second)) || first.name.localeCompare(second.name)));
    });
    const totalPages = $derived(Math.max(1, Math.ceil(filteredResources.length / pageSize)));
    $effect(() => {
        if (page_ > totalPages) {
            page_ = totalPages;
        }
    });
    const currentPage = $derived(Math.min(page_, totalPages));
    const paginatedResources = $derived(filteredResources.slice((currentPage - 1) * pageSize, currentPage * pageSize));
    const rangeStart = $derived(filteredResources.length === 0 ? 0 : (currentPage - 1) * pageSize + 1);
    const rangeEnd = $derived(Math.min(currentPage * pageSize, filteredResources.length));
    const summary = $derived(filteredResources.length === 0 ? '0 resources' : `${rangeStart}-${rangeEnd} of ${filteredResources.length}`);

    // Blade: $wire.saveListView('environment', mode) remembers the view in a cookie.
    function setViewMode(mode: ViewMode): void {
        viewMode = mode;
        page_ = 1;
        const token = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '';
        fetch(props.listViewUrl, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-CSRF-TOKEN': token, 'X-Requested-With': 'XMLHttpRequest' },
            body: JSON.stringify({ view: mode }),
            keepalive: true,
        }).catch(() => {});
    }

    function setPageSize(size: number): void {
        pageSize = size;
        page_ = 1;
    }

    // Realtime statuses: a status event of the team (applications, services) or of the user (databases) loads the
    // rows again. The rows URL has no project UUID, so the request never switches the session team.
    async function refreshResources(): Promise<void> {
        const response = await fetch(props.resourcesUrl, { headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' }, credentials: 'same-origin' }).catch(() => null);
        if (!response?.ok) {
            return;
        }
        const body = (await response.json().catch(() => null)) as { resources?: EnvironmentResource[] } | null;
        if (body?.resources) {
            resources = body.resources;
        }
    }
    const auth = $derived(page.props.auth as { user?: { id: number } | null; team?: { id: number } | null } | undefined);
    $effect(() => {
        const echo = getEcho();
        const teamId = auth?.team?.id;
        const userId = auth?.user?.id;
        if (!echo) {
            return;
        }
        const listener = () => void refreshResources();
        const subscriptions: [string, string][] = [];
        if (teamId !== undefined) {
            subscriptions.push([`team.${teamId}`, 'ApplicationStatusChanged'], [`team.${teamId}`, 'ServiceStatusChanged']);
        }
        if (userId !== undefined) {
            subscriptions.push([`user.${userId}`, 'DatabaseStatusChanged']);
        }
        for (const [channel, event] of subscriptions) {
            echo.private(channel).listen(event, listener);
        }
        return () => {
            for (const [channel, event] of subscriptions) {
                echo.private(channel).stopListening(event, listener);
            }
        };
    });

    const hidden = (shown: unknown): string | undefined => (shown ? undefined : 'display: none;');
    const canvasItem = 'relative flex h-7.5 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-[12px] font-medium transition-colors';
    const idle = 'text-neutral-400 hover:bg-neutral-100 hover:text-black dark:hover:text-white';
    const badgeClasses = 'inline-flex max-w-full items-center whitespace-nowrap text-neutral-700 dark:text-fg gap-1.5 text-[13px]';
    const badgeInteractive = 'relative isolate before:absolute before:-inset-x-1.5 before:-inset-y-1 before:-z-10 before:rounded-md before:transition-colors hover:before:bg-neutral-100 dark:hover:before:bg-white/[0.07]';
</script>

{#snippet marker(security: ImageScanMarkerData | null)}
    <!-- components/image-scan/marker.blade.php (bind variant) -->
    {#if security?.text}
        <span role="img" aria-label={security.label} data-tooltip={security.tooltip || undefined} data-tooltip-wrap
            class={['inline-flex shrink-0 items-center gap-1 text-xs font-medium leading-none text-neutral-700 dark:text-white relative', security.tooltip && 'cursor-help']}>
            <span class={['contents', security.status === 'update_now' ? 'text-error' : 'text-neutral-500 dark:text-fg-dim']}>
                <Reicon name="shield-alert" class="shrink-0" />
            </span>
            <span aria-hidden="true">{security.text}</span>
        </span>
    {/if}
{/snippet}

{#snippet managedMarker(managed: boolean)}
    {#if managed}
        <span title="Managed by coolify.json" class="relative inline-flex shrink-0 text-neutral-400 dark:text-fg-faint"><Reicon name="file-content" class="size-3.5" /></span>
    {/if}
{/snippet}

{#snippet noMatches(card: boolean)}
    <div style={hidden(filteredResources.length === 0)}
        class={card
            ? 'flex min-h-52 flex-col items-center justify-center rounded-xl border border-neutral-200 bg-white px-6 text-center dark:border-white/[0.08] dark:bg-white/[0.05]'
            : 'flex min-h-52 flex-col items-center justify-center px-6 text-center'}>
        <Reicon name="search" class="mb-3 size-6 text-neutral-300 dark:text-fg-faint" />
        <p class="text-[13px] font-medium">No matching resources</p>
        <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">
            Try a different search or filter.
        </p>
    </div>
{/snippet}

<div>
    <div class="w-full">
        <header class="mb-5 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div class="min-w-0">
                <div class="flex min-w-0 items-center gap-1.5">
                    <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">{environment.name}</h1>
                    {#if environment.editUrl}
                        <AppLink href={environment.editUrl}
                            class="flex size-7 shrink-0 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                            title="Environment settings"
                            aria-label="Open settings for {environment.name}">
                            <Reicon name="settings" />
                        </AppLink>
                    {/if}
                </div>
                <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                    <span>{`${resources.length} ${resources.length === 1 ? 'resource' : 'resources'}`}</span>
                    in <AppLink href={project.url}
                        class="font-medium text-neutral-700 underline-offset-2 hover:text-black hover:underline dark:text-fg dark:hover:text-white"
                        title="Show all environments in {project.name}">{project.name}</AppLink>
                </p>
            </div>
            <div class="flex flex-wrap items-center gap-2 sm:shrink-0">
                {#if environment.configStatus}
                    <SyncBadge status={environment.configStatus} href={environment.configUrl} class="mr-2" />
                {/if}
                {#if isEmpty}
                    <!-- The list toolbar (with its canvas switch) is hidden when there are no resources. -->
                    <div class="view-toggle">
                        <AppLink href={environment.canvasUrl}
                            class="{canvasItem} {idle}" title="Canvas view (experimental): see everything and how it connects">
                            <Reicon name="deploy-canvas" class="size-3.5" />
                            Canvas
                            <span
                                class="ml-0.5 inline-flex items-center rounded-full bg-coollabs px-1.5 py-px text-[10px] leading-4 font-semibold text-white">
                                Try it
                            </span>
                        </AppLink>
                    </div>
                {/if}
                <AppLink href={environment.sharedVariablesUrl}
                    class="button whitespace-nowrap"
                    title="Shared variables for this environment"
                    aria-label="Shared variables for {environment.name}">
                    <Reicon name="variables" class="size-3.5" />
                    Shared variables
                </AppLink>
                {#if environment.createResourceUrl}
                    <AppLink href={environment.createResourceUrl}
                        class="button whitespace-nowrap button-highlighted">
                        <Reicon name="plus" class="size-3.5" />
                        New resource
                    </AppLink>
                {/if}
            </div>
        </header>

        {#if environment.configUrl && environment.configStatus?.needs_attention}
            <ConfigAttention status={environment.configStatus} href={environment.configUrl} class="mb-4" />
        {/if}

        {#if isEmpty}
            <Empty title="No resources yet"
                description="Add an application, database, or service to this environment."
                iconName="layers">
                {#snippet children()}
                    {#if environment.createResourceUrl}
                        <div class="flex flex-wrap items-center justify-center gap-2">
                            <AppLink href={environment.createResourceUrl} class="button">
                                <Reicon name="plus" class="size-3.5" />
                                Add resource
                            </AppLink>
                            {#if environment.configUrl && !environment.configStatus}
                                <AppLink href={environment.configUrl} class="button" title="Create the resources from a coolify.json file">
                                    <Reicon name="file-content" class="size-3.5" />
                                    Use a config file
                                </AppLink>
                            {/if}
                        </div>
                    {/if}
                {/snippet}
            </Empty>
        {:else}
            <div class="mb-3 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div class="relative w-full sm:max-w-sm">
                    <Reicon name="search"
                        class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input value={searchInput} oninput={onSearchInput} type="search"
                        placeholder="Search resources"
                        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                    <button style={hidden(search)} onclick={clearSearch} type="button"
                        class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                        aria-label="Clear search">
                        <span class="text-sm leading-none">×</span>
                    </button>
                </div>

                <div class="flex flex-wrap items-center gap-2">
                    <TableDropdown panelClass="w-64! overflow-hidden! p-0!" multiselectable>
                        {#snippet trigger(open)}
                            <button type="button" class={['button max-w-64', activeFilterCount > 0 && 'button-highlighted']}
                                title={activeFilterCount > 0 ? filterButtonText : 'Filter'}
                                aria-haspopup="listbox" aria-expanded={open}>
                                <svg class="size-3.5 opacity-65" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                    <path d="M4 6h16M7 12h10M10 18h4" stroke="currentColor" stroke-width="1.7"
                                        stroke-linecap="round" />
                                </svg>
                                <span class="truncate normal-case">{activeFilterCount > 0 ? filterButtonText : 'Filter'}</span>
                                <span style={hidden(activeFilterCount > 0)}
                                    class="shrink-0 rounded-full bg-neutral-100 px-1.5 py-0.5 text-[10px] font-medium text-neutral-500 dark:bg-white/[0.07] dark:text-fg-dim">{activeFilterCount}</span>
                            </button>
                        {/snippet}
                        {#snippet children()}
                            <div class="max-h-80 overflow-y-auto p-1">
                                {#each filterGroups as group (group.key)}
                                    <div style={hidden(group.options.length > 0)}>
                                        <div class="px-2 pt-2 pb-1 text-[10px] font-semibold uppercase tracking-wide text-neutral-400 dark:text-fg-faint">{group.label}</div>
                                        {#each group.options as option (`${group.key}-${option.value}`)}
                                            {@const selected = filters[group.key].includes(option.value)}
                                            <button type="button" class="listbox-option"
                                                onclick={() => toggleFilter(group.key, option.value)}>
                                                <span class="min-w-0 flex-1 truncate">{option.label}</span>
                                                <span
                                                    class={['flex size-4 shrink-0 items-center justify-center rounded-[5px] border', selected
                                                        ? 'border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white'
                                                        : 'border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]']}>
                                                    <svg style={hidden(selected)} class="size-3"
                                                        viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                                        <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor"
                                                            stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
                                                    </svg>
                                                </span>
                                            </button>
                                        {/each}
                                    </div>
                                {/each}
                            </div>
                            <div class="border-t border-neutral-200 bg-white p-1 dark:border-white/10 dark:bg-raised">
                                <button type="button" class="listbox-option justify-center! text-center!"
                                    onclick={clearFilters}>
                                    Clear filters
                                </button>
                            </div>
                        {/snippet}
                    </TableDropdown>

                    <div class={viewMode === 'grid' ? '' : 'min-[769px]:hidden'}>
                        <TableDropdown panelClass="w-48!">
                            {#snippet trigger(open)}
                                <button type="button" class="button" aria-haspopup="listbox" aria-expanded={open}>
                                    <svg class="size-3.5 opacity-65" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                        <path d="M8 5v14m0 0-3-3m3 3 3-3M16 19V5m0 0-3 3m3-3 3 3"
                                            stroke="currentColor" stroke-width="1.7" stroke-linecap="round"
                                            stroke-linejoin="round" />
                                    </svg>
                                    Sort
                                </button>
                            {/snippet}
                            {#snippet children(close)}
                                {#each sortOptions as option (option.value)}
                                    <button type="button"
                                        class="listbox-option"
                                        onclick={() => { sortBy = option.value; close(); page_ = 1; }}>
                                        <span class="flex-1">{option.label}</span>
                                        <svg style={hidden(sortBy === option.value)} class="size-3.5 text-black dark:text-fg"
                                            viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                            <path d="m2.5 6.25 2.1 2.1 4.9-5" stroke="currentColor"
                                                stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" />
                                        </svg>
                                    </button>
                                {/each}
                            {/snippet}
                        </TableDropdown>
                    </div>

                    <CanvasViewToggle {viewMode} canvasUrl={environment.canvasUrl} onchange={setViewMode} />
                </div>
            </div>

            <div style={hidden(viewMode === 'table')}
                class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                <div
                    class="environment-resource-grid border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <SortHeader label="Resource" asc="name-asc" desc="name-desc" bind:sortBy then={() => (page_ = 1)} />
                    <SortHeader label="Type" asc="type-asc" desc="type-desc" bind:sortBy then={() => (page_ = 1)} class="resource-type" />
                    <SortHeader label="Status" asc="status-asc" desc="status-desc" bind:sortBy then={() => (page_ = 1)} />
                    <SortHeader label="Domain" asc="domain-asc" desc="domain-desc" bind:sortBy then={() => (page_ = 1)} class="resource-domain" />
                    <SortHeader label="Target" asc="server-asc" desc="server-desc" bind:sortBy then={() => (page_ = 1)} class="resource-server" />
                    <div class="resource-tags">Tags</div>
                </div>

                {#each paginatedResources as item (item.uuid)}
                    <div
                        class="environment-resource-grid group relative min-h-14 items-center border-b border-neutral-200 px-4 py-2.5 transition-colors last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                        <AppLink href={item.hrefLink} class="absolute inset-0" aria-label="Open {item.name}"></AppLink>
                        <div class="flex min-w-0 items-center gap-3">
                            <div
                                class="flex size-8 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-dim">
                                <span class="contents"><ResourceLogo logo={item.logo} icon={item.icon} /></span>
                            </div>
                            <div class="min-w-0">
                                <div class="flex min-w-0 items-center gap-1.5">
                                    <AppLink href={item.hrefLink}
                                        class="relative block truncate text-[13px] font-semibold text-black hover:underline dark:text-fg">{item.name}</AppLink>
                                    {@render managedMarker(item.managed)}
                                    {@render marker(item.security)}
                                    {#if item.type === 'service' && item.updateAvailable}
                                        <span class="size-2 shrink-0 rounded-full bg-coollabs dark:bg-warning" title="Template update available"></span>
                                    {/if}
                                </div>
                                <p class="truncate text-[11px] text-neutral-500 dark:text-fg-faint"
                                    style={hidden(item.description?.trim())}>{item.description ?? ''}</p>
                                <div class="mobile-resource-domain min-w-0">
                                    {#if item.fqdn}
                                        <a href={firstDomain(item.fqdn)} target="_blank" rel="noopener noreferrer"
                                            class="relative z-10 block truncate text-[11px] text-neutral-500 hover:underline dark:text-fg-dim">{displayDomain(item.fqdn)}</a>
                                    {/if}
                                </div>
                            </div>
                        </div>

                        <div class="resource-type min-w-0">
                            <button type="button"
                                class="table-filter-value truncate text-[12px] text-neutral-600 dark:text-fg-dim"
                                onclick={() => toggleFilter('typeFilters', item.type)}
                                title="Filter by {item.typeLabel}">{item.typeLabel}</button>
                        </div>

                        <div class="min-w-0">
                            <!-- components/status-badge.blade.php (dynamic, as="button") -->
                            <button type="button" class="{badgeClasses} {badgeInteractive} table-filter-value table-filter-badge"
                                onclick={() => toggleFilter('statusFilters', statusState(item))}
                                title="{statusTitle(item)} · Filter by {statusLabel(item)}">
                                <span class="size-1.5 shrink-0 rounded-full {statusDotClass(item)}"></span>
                                <span class="truncate">{statusLabel(item)}</span>
                            </button>
                        </div>

                        <div class="resource-domain min-w-0">
                            {#if item.fqdn}
                                <a href={firstDomain(item.fqdn)} target="_blank"
                                    class="relative inline-block max-w-full truncate align-middle text-[12px] text-neutral-600 hover:underline dark:text-fg-dim">{displayDomain(item.fqdn)}</a>
                            {/if}
                            <span style={hidden(!item.fqdn)} class="text-[12px] text-neutral-400 dark:text-fg-faint">-</span>
                        </div>

                        <div class="resource-server min-w-0">
                            <button type="button"
                                class="table-filter-value truncate text-[12px] text-neutral-600 dark:text-fg-dim"
                                onclick={() => toggleFilter('serverFilters', serverName(item))}
                                title="Filter by {serverName(item)}">{serverName(item)}</button>
                        </div>

                        <div class="resource-tags flex min-w-0 items-center gap-1 overflow-hidden">
                            {#each item.tags.slice(0, 2) as tag (tag.id)}
                                <a href="/tags/{tag.name}"
                                    class="relative max-w-24 truncate rounded-md border border-neutral-200 bg-neutral-50 px-1.5 py-0.5 text-[10px] text-neutral-500 hover:text-black dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-faint dark:hover:text-fg">{tag.name}</a>
                            {/each}
                            <span style={hidden(item.tags.length > 2)}
                                class="text-[10px] text-neutral-400 dark:text-fg-faint">{`+${item.tags.length - 2}`}</span>
                            <span style={hidden(item.tags.length === 0)}
                                class="text-[12px] text-neutral-400 dark:text-fg-faint">-</span>
                        </div>
                    </div>
                {/each}

                {@render noMatches(false)}
                <ClientPagination total={filteredResources.length} show={filteredResources.length > 0}
                    {summary} bind:page={page_} {totalPages} onpagesize={setPageSize}
                    storageKey="coolify.page-size.environment-resources" />
            </div>

            <div style={hidden(viewMode === 'grid')}>
                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    {#each paginatedResources as item (item.uuid)}
                        <article
                            class="group relative flex min-h-28 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]">
                            <AppLink href={item.hrefLink} class="absolute inset-0 rounded-xl" aria-label="Open {item.name}"></AppLink>

                            <div class="flex items-start gap-3">
                                <div
                                    class="flex size-8 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                    <span class="contents"><ResourceLogo logo={item.logo} icon={item.icon} /></span>
                                </div>
                                <div class="min-w-0 flex-1">
                                    <div class="flex min-w-0 items-center gap-1.5">
                                        <h2
                                            class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">{item.name}</h2>
                                        {@render managedMarker(item.managed)}
                                        {@render marker(item.security)}
                                        {#if item.type === 'service' && item.updateAvailable}
                                            <span class="size-2 shrink-0 rounded-full bg-coollabs dark:bg-warning" title="Template update available"></span>
                                        {/if}
                                    </div>
                                    <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">{item.typeLabel}</p>
                                </div>
                                <span class={badgeClasses} title={statusTitle(item)}>
                                    <span class="size-1.5 shrink-0 rounded-full {statusDotClass(item)}"></span>
                                    <span class="truncate">{statusLabel(item)}</span>
                                </span>
                            </div>
                            <div class="mt-auto flex min-w-0 flex-col gap-0.5 pt-4">
                                <p class="min-h-4 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                    <span style={hidden(item.description)}>{item.description ?? ''}</span>
                                </p>
                                {#if item.fqdn}
                                    <a href={firstDomain(item.fqdn)} target="_blank" rel="noopener noreferrer"
                                        class="relative z-10 max-w-full self-start truncate text-[11px] text-neutral-500 hover:underline dark:text-fg-dim"
                                        title={displayDomain(item.fqdn)}>{displayDomain(item.fqdn)}</a>
                                {/if}
                            </div>
                        </article>
                    {/each}
                </div>

                {@render noMatches(true)}
                <ClientPagination total={filteredResources.length} show={filteredResources.length > 0}
                    class="mt-3 rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]"
                    {summary} bind:page={page_} {totalPages} onpagesize={setPageSize}
                    storageKey="coolify.page-size.environment-resources" />
            </div>
        {/if}
    </div>
</div>
