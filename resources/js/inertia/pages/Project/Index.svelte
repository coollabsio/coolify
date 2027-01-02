<script lang="ts">
    // livewire/project/index.blade.php: the projects of the current team, as a grid or a table, with search,
    // sorting, and paging in the browser.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import CanvasViewToggle from '@/components/projects/CanvasViewToggle.svelte';
    import ClientPagination from '@/components/ui/ClientPagination.svelte';
    import ListSearch from '@/components/ui/ListSearch.svelte';
    import ListSearchEmpty from '@/components/ui/ListSearchEmpty.svelte';
    import ListSort from '@/components/ui/ListSort.svelte';
    import CreateProjectForm from '@/components/projects/CreateProjectForm.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import CheckMark from '@/components/ui/table/CheckMark.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';
    import { listPages, sortRows } from '@/lib/clientList.svelte';
    import { saveListView } from '@/lib/listView';

    type ProjectItem = {
        uuid: string;
        name: string;
        description: string | null;
        iconUrl: string | null;
        href: string;
        environmentCount: number;
        resourceCount: number;
        serverNames: string[];
        createdAt: string;
        settingsHref: string | null;
        addResourceHref: string | null;
    };
    type ViewMode = 'table' | 'grid';

    let { projects, viewMode: initialViewMode, canCreate, urls }: {
        projects: ProjectItem[];
        viewMode: ViewMode;
        canCreate: boolean;
        urls: { store: string; saveView: string; canvas: string; onboarding: string };
    } = $props();

    // svelte-ignore state_referenced_locally (the remembered view when the page opened)
    let viewMode = $state<ViewMode>(initialViewMode);
    let search = $state('');
    let sortBy = $state('name-asc');

    let serverFilters = $state<string[]>([]);
    const serverOptions = $derived([...new Set(projects.flatMap((project) => project.serverNames))]
        .sort((a, b) => a.localeCompare(b)));
    const serverSummary = (names: string[]) => names.length > 1 ? `${names[0]} +${names.length - 1}` : names[0];
    const filterLabel = $derived(serverSummary(serverFilters) ?? 'Filter');

    function toggleServerFilter(server: string): void {
        serverFilters = serverFilters.includes(server)
            ? serverFilters.filter((name) => name !== server)
            : [...serverFilters, server];
        pages.toFirst();
    }

    const sortOptions = [
        { value: 'name-asc', label: 'Name A–Z' },
        { value: 'name-desc', label: 'Name Z–A' },
        { value: 'resources-desc', label: 'Most resources' },
        { value: 'environments-desc', label: 'Most environments' },
    ];

    const sortValues: Record<string, (project: ProjectItem) => string | number> = {
        name: (project) => project.name,
        server: (project) => project.serverNames[0] || '',
        resources: (project) => Number(project.resourceCount),
        environments: (project) => Number(project.environmentCount),
        created: (project) => Date.parse(project.createdAt) || 0,
        description: (project) => project.description || '',
    };

    const filteredProjects = $derived.by(() => {
        const query = search.trim().toLowerCase();
        const matches = projects.filter((project) => {
            if (serverFilters.length && !project.serverNames.some((server) => serverFilters.includes(server))) {
                return false;
            }
            return !query || [project.name, project.description, ...project.serverNames].filter(Boolean).join(' ').toLowerCase().includes(query);
        });
        return sortRows(matches, sortBy, sortValues);
    });
    const pages = listPages(() => filteredProjects);

    function setViewMode(mode: ViewMode): void {
        viewMode = mode;
        pages.toFirst();
        saveListView(urls.saveView, mode);
    }

    const plural = (count: number, word: string): string => (Number(count) === 1 ? word : `${word}s`);
</script>

<div class="application-settings-form w-full">
    <div class="w-full">
        <header class="mb-5 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <h1 class="min-w-0 truncate text-[24px]! leading-7! font-semibold! tracking-tight!">Projects</h1>
            {#if canCreate}
                <div class="w-fit shrink-0">
                    <Modal title="New Project">
                        {#snippet trigger()}
                            <button type="button"
                                class="button button-highlighted">
                                <Reicon name="plus" class="size-3.5" />
                                New project
                            </button>
                        {/snippet}
                        <CreateProjectForm url={urls.store} />
                    </Modal>
                </div>
            {/if}
        </header>

        {#if projects.length === 0}
            <Empty title="No projects yet"
                description="Create a project to organize your environments and resources."
                iconName="projects">
                <AppLink class="text-[12px] font-medium text-coollabs hover:underline dark:text-brand-light"
                    href={urls.onboarding}>
                    Open onboarding
                </AppLink>
            </Empty>
        {:else}
            <div class="mb-3 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <ListSearch placeholder="Search projects" bind:search onchange={pages.toFirst} />

                <div class="flex flex-wrap items-center gap-2">
                    {#if serverOptions.length > 0}
                        <TableDropdown panelClass="w-64! overflow-hidden! p-0!" multiselectable>
                            {#snippet trigger(open)}
                                <button type="button" class={['button max-w-64', serverFilters.length > 0 && 'button-highlighted']}
                                    title={filterLabel}
                                    aria-haspopup="listbox" aria-expanded={open}>
                                    <svg class="size-3.5 opacity-65" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                        <path d="M4 6h16M7 12h10M10 18h4" stroke="currentColor" stroke-width="1.7"
                                            stroke-linecap="round" />
                                    </svg>
                                    <span class="truncate">{filterLabel}</span>
                                </button>
                            {/snippet}
                            {#snippet children()}
                                <div class="max-h-80 overflow-y-auto p-1">
                                    <div class="px-2 pt-2 pb-1 text-[10px] font-semibold uppercase tracking-wide text-neutral-400 dark:text-fg-faint">Servers</div>
                                    {#each serverOptions as server (server)}
                                        {@const selected = serverFilters.includes(server)}
                                        <button type="button" class="listbox-option" aria-pressed={selected} onclick={() => toggleServerFilter(server)}>
                                            <span class="min-w-0 flex-1 truncate">{server}</span>
                                            <CheckMark {selected} />
                                        </button>
                                    {/each}
                                </div>
                                <div class="border-t border-neutral-200 bg-white p-1 dark:border-white/10 dark:bg-raised">
                                    <button type="button" class="listbox-option justify-center! text-center!"
                                        onclick={() => { serverFilters = []; pages.toFirst(); }}>
                                        Clear filters
                                    </button>
                                </div>
                            {/snippet}
                        </TableDropdown>
                    {/if}

                    <div class={viewMode === 'grid' ? '' : 'min-[641px]:hidden'}>
                        <ListSort options={sortOptions} bind:sortBy onchange={pages.toFirst} />
                    </div>

                    <CanvasViewToggle {viewMode} canvasUrl={urls.canvas} onchange={setViewMode} />
                </div>
            </div>

            <div style:display={viewMode === 'grid' ? null : 'none'}>
                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    {#each pages.shown as project (project.uuid)}
                        <article
                            class="group relative flex min-h-28 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]">
                            <AppLink href={project.href} class="absolute inset-0 rounded-xl"
                                aria-label={`Open ${project.name}`}></AppLink>
                            <div class="flex items-start gap-3">
                                <div
                                    class="resource-glyph flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500">
                                    {#if project.iconUrl}
                                        <img src={project.iconUrl} alt={`${project.name} icon`} class="h-full w-full rounded-lg object-cover">
                                    {:else}
                                        <Reicon name="projects" />
                                    {/if}
                                </div>
                                <div class="min-w-0 flex-1 self-center">
                                    <h2
                                        class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">{project.name}</h2>
                                    <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint"
                                        style:display={project.description?.trim() ? null : 'none'}>{project.description ?? ''}</p>
                                </div>
                            </div>

                            {#if project.serverNames.length}
                                <p class="relative z-10 mt-2 mb-2.5 w-fit max-w-full truncate text-[11px] text-neutral-500 dark:text-fg-dim"
                                    data-tooltip={project.serverNames.join(', ')}>{serverSummary(project.serverNames)}</p>
                            {/if}

                            <div class="mt-auto flex items-center justify-between gap-3 border-t border-neutral-100 pt-2.5 dark:border-white/[0.06]">
                                <p class="project-card-stats relative z-10 min-w-0">
                                    <b>{project.environmentCount}</b>
                                    <span>{plural(project.environmentCount, 'environment')}</span>
                                    <span class="project-card-stats-dot" aria-hidden="true">&middot;</span>
                                    <b>{project.resourceCount}</b>
                                    <span>{plural(project.resourceCount, 'resource')}</span>
                                </p>

                                <div class="relative z-10 flex shrink-0 items-center gap-0.5">
                                    <AppLink style={project.addResourceHref ? undefined : 'display: none;'} href={project.addResourceHref ?? ''}
                                        class="card-icon-button flex size-7.5 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black"
                                        title="Add resource" aria-label={`Add resource to ${project.name}`}>
                                        <Reicon name="plus" class="size-3" />
                                    </AppLink>
                                    <AppLink style={project.settingsHref ? undefined : 'display: none;'} href={project.settingsHref ?? ''}
                                        class="card-icon-button flex size-7.5 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black"
                                        title="Project settings" aria-label={`Open settings for ${project.name}`}>
                                        <Reicon name="settings" class="size-3" />
                                    </AppLink>
                                </div>
                            </div>
                        </article>
                    {/each}
                </div>
                <ClientPagination total={filteredProjects.length} show={filteredProjects.length > 0}
                    class="mt-3 rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]"
                    summary={pages.summary} bind:page={pages.page} totalPages={pages.totalPages} onpagesize={pages.resize}
                    storageKey="coolify.page-size.projects" options={[12, 24, 48, 96]} />
            </div>

            <div style:display={viewMode === 'table' ? null : 'none'}
                class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                <div
                    class="projects-table-grid border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <SortHeader label="Project" asc="name-asc" desc="name-desc" bind:sortBy then={pages.toFirst} />
                    <SortHeader label="Contents" asc="resources-asc" desc="resources-desc" first="desc" bind:sortBy then={pages.toFirst} />
                    <SortHeader label="Server" asc="server-asc" desc="server-desc" bind:sortBy then={pages.toFirst} />
                    <SortHeader label="Created" asc="created-asc" desc="created-desc" first="desc" bind:sortBy then={pages.toFirst} />
                    <SortHeader label="Description" asc="description-asc" desc="description-desc" bind:sortBy then={pages.toFirst}
                        class="project-description" />
                    <span class="text-right">Actions</span>
                </div>

                {#each pages.shown as project (project.uuid)}
                    <div
                        class="projects-table-grid group min-h-14 items-center border-b border-neutral-200 px-4 py-2.5 transition-colors last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                        <div class="flex min-w-0 items-center gap-3">
                            <div
                                class="resource-glyph flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500">
                                {#if project.iconUrl}
                                    <img src={project.iconUrl} alt={`${project.name} icon`} class="h-full w-full rounded-lg object-cover">
                                {:else}
                                    <Reicon name="projects" />
                                {/if}
                            </div>
                            <AppLink href={project.href}
                                class="truncate text-[13px] font-semibold text-black hover:underline dark:text-fg">{project.name}</AppLink>
                        </div>

                        <div class="flex items-center gap-3 text-[12px] font-medium text-neutral-600 dark:text-fg-dim">
                            <span class="inline-flex items-center gap-1" data-tooltip="Environments"
                                aria-label="Environments">
                                <Reicon name="layers" class="size-3.5 text-neutral-400 dark:text-fg-faint" />
                                <span>{project.environmentCount}</span>
                            </span>
                            <span class="inline-flex items-center gap-1" data-tooltip="Resources" aria-label="Resources">
                                <Reicon name="grid" class="size-3.5 text-neutral-400 dark:text-fg-faint" />
                                <span>{project.resourceCount}</span>
                            </span>
                        </div>
                        <div class="flex min-w-0 items-center gap-1 text-[12px] text-neutral-600 dark:text-fg-dim">
                            {#if project.serverNames.length}
                                <button type="button" class="table-filter-value truncate"
                                    onclick={() => toggleServerFilter(project.serverNames[0])}
                                    title={`Filter by ${project.serverNames[0]}`}>{project.serverNames[0]}</button>
                                {#if project.serverNames.length > 1}
                                    <span class="shrink-0 text-neutral-400 dark:text-fg-faint"
                                        data-tooltip={project.serverNames.join(', ')}>+{project.serverNames.length - 1}</span>
                                {/if}
                            {:else}
                                <span class="text-neutral-400 dark:text-fg-faint">-</span>
                            {/if}
                        </div>
                        <div class="truncate text-[12px] text-neutral-500 dark:text-fg-dim">{project.createdAt}</div>
                        <p class="project-description truncate text-[12px] text-neutral-500 dark:text-fg-dim">{project.description || '-'}</p>

                        <div class="flex items-center justify-end gap-0.5">
                            <AppLink style={project.addResourceHref ? undefined : 'display: none;'} href={project.addResourceHref ?? ''}
                                class="flex size-7 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                                title="Add resource" aria-label={`Add resource to ${project.name}`}>
                                <Reicon name="plus" class="size-3.5" />
                            </AppLink>
                            <AppLink style={project.settingsHref ? undefined : 'display: none;'} href={project.settingsHref ?? ''}
                                class="flex size-7 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                                title="Project settings" aria-label={`Open settings for ${project.name}`}>
                                <Reicon name="settings" class="size-3.5" />
                            </AppLink>
                        </div>
                    </div>
                {/each}
                <ClientPagination total={filteredProjects.length} show={filteredProjects.length > 0}
                    summary={pages.summary} bind:page={pages.page} totalPages={pages.totalPages} onpagesize={pages.resize}
                    storageKey="coolify.page-size.projects" options={[12, 24, 48, 96]} />
            </div>

            {#if filteredProjects.length === 0}
                <ListSearchEmpty title="No matching projects" />
            {/if}
        {/if}
    </div>
</div>
