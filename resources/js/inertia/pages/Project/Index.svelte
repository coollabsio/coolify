<script lang="ts">
    // livewire/project/index.blade.php: the projects of the current team, as a grid or a table, with search,
    // sorting, and paging in the browser.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import CanvasViewToggle from '@/components/projects/CanvasViewToggle.svelte';
    import ClientPagination from '@/components/ui/ClientPagination.svelte';
    import CreateProjectForm from '@/components/projects/CreateProjectForm.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';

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
    let page = $state(1);
    let pageSize = $state(12);

    let serverFilters = $state<string[]>([]);
    const serverOptions = $derived([...new Set(projects.flatMap((project) => project.serverNames))]
        .sort((a, b) => a.localeCompare(b)));
    const serverSummary = (names: string[]) => names.length > 1 ? `${names[0]} +${names.length - 1}` : names[0];
    const filterLabel = $derived(serverSummary(serverFilters) ?? 'Filter');

    function toggleServerFilter(server: string): void {
        serverFilters = serverFilters.includes(server)
            ? serverFilters.filter((name) => name !== server)
            : [...serverFilters, server];
        page = 1;
    }

    const sortOptions = [
        { value: 'name-asc', label: 'Name A–Z' },
        { value: 'name-desc', label: 'Name Z–A' },
        { value: 'resources-desc', label: 'Most resources' },
        { value: 'environments-desc', label: 'Most environments' },
    ];

    // x-model.debounce.150ms="search" x-on:input="page = 1": the page resets at once, the search 150 ms after
    // the last keystroke.
    let searchInput = $state<HTMLInputElement>();
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(event: Event & { currentTarget: HTMLInputElement }): void {
        const value = event.currentTarget.value;
        page = 1;
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (search = value), 150);
    }
    $effect(() => () => clearTimeout(searchTimer));

    function clearSearch(): void {
        clearTimeout(searchTimer);
        search = '';
        page = 1;
        if (searchInput) {
            searchInput.value = '';
        }
    }

    type SortValue = (project: ProjectItem) => string | number;
    const sortValues: Record<string, SortValue> = {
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
        const [column, direction] = sortBy.split('-');
        const sortValue = sortValues[column] || sortValues.name;
        const order = direction === 'desc' ? -1 : 1;
        const compare = (first: string | number, second: string | number): number =>
            typeof first === 'number' ? first - (second as number) : first.localeCompare(second as string);

        return matches.sort((first, second) => order * compare(sortValue(first), sortValue(second)) || first.name.localeCompare(second.name));
    });
    const totalPages = $derived(Math.max(1, Math.ceil(filteredProjects.length / pageSize)));
    // The paginatedProjects getter of the Blade page moves the page back when the list got shorter.
    $effect(() => {
        if (page > totalPages) {
            page = totalPages;
        }
    });
    const currentPage = $derived(Math.min(page, totalPages));
    const paginatedProjects = $derived(filteredProjects.slice((currentPage - 1) * pageSize, (currentPage - 1) * pageSize + pageSize));
    const rangeStart = $derived(filteredProjects.length === 0 ? 0 : (currentPage - 1) * pageSize + 1);
    const rangeEnd = $derived(Math.min(currentPage * pageSize, filteredProjects.length));
    const summary = $derived(`${rangeStart}-${rangeEnd} of ${filteredProjects.length}`);

    function setPageSize(size: number): void {
        pageSize = size;
        page = 1;
    }

    /** RemembersCanvasView::saveListView() of the Livewire page: a cookie that the next visit reads. */
    function setViewMode(mode: ViewMode): void {
        viewMode = mode;
        page = 1;
        const token = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '';
        fetch(urls.saveView, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-CSRF-TOKEN': token, 'X-Requested-With': 'XMLHttpRequest' },
            body: JSON.stringify({ view: mode }),
            credentials: 'same-origin',
        }).catch(() => {});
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
                <div class="relative w-full sm:max-w-sm">
                    <Reicon name="search"
                        class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input bind:this={searchInput} oninput={onSearchInput} type="search"
                        placeholder="Search projects"
                        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                    <button style:display={search ? null : 'none'} onclick={clearSearch} type="button"
                        class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                        aria-label="Clear search">
                        <span class="text-sm leading-none">×</span>
                    </button>
                </div>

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
                                            <span class={['flex size-4 shrink-0 items-center justify-center rounded-[5px] border', selected
                                                ? 'border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white'
                                                : 'border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]']}>
                                                {#if selected}
                                                    <svg class="size-3" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                                        <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor"
                                                            stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
                                                    </svg>
                                                {/if}
                                            </span>
                                        </button>
                                    {/each}
                                </div>
                                <div class="border-t border-neutral-200 bg-white p-1 dark:border-white/10 dark:bg-raised">
                                    <button type="button" class="listbox-option justify-center! text-center!"
                                        onclick={() => { serverFilters = []; page = 1; }}>
                                        Clear filters
                                    </button>
                                </div>
                            {/snippet}
                        </TableDropdown>
                    {/if}

                    <div class={viewMode === 'grid' ? '' : 'min-[641px]:hidden'}>
                        <TableDropdown panelClass="w-52!">
                            {#snippet trigger(open)}
                                <button type="button" class="button" aria-haspopup="listbox" aria-expanded={open}>
                                    <svg class="size-3.5 opacity-65" viewBox="0 0 24 24" fill="none"
                                        aria-hidden="true">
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
                                        onclick={() => { sortBy = option.value; close(); page = 1; }}>
                                        <span class="flex-1">{option.label}</span>
                                        <svg style:display={sortBy === option.value ? null : 'none'} class="size-3.5 text-black dark:text-fg"
                                            viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                            <path d="m2.5 6.25 2.1 2.1 4.9-5" stroke="currentColor"
                                                stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" />
                                        </svg>
                                    </button>
                                {/each}
                            {/snippet}
                        </TableDropdown>
                    </div>

                    <CanvasViewToggle {viewMode} canvasUrl={urls.canvas} onchange={setViewMode} />
                </div>
            </div>

            <div style:display={viewMode === 'grid' ? null : 'none'}>
                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    {#each paginatedProjects as project (project.uuid)}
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
                    {summary} bind:page {totalPages} onpagesize={setPageSize}
                    storageKey="coolify.page-size.projects" options={[12, 24, 48, 96]} />
            </div>

            <div style:display={viewMode === 'table' ? null : 'none'}
                class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                <div
                    class="projects-table-grid border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <SortHeader label="Project" asc="name-asc" desc="name-desc" bind:sortBy then={() => (page = 1)} />
                    <SortHeader label="Contents" asc="resources-asc" desc="resources-desc" first="desc" bind:sortBy then={() => (page = 1)} />
                    <SortHeader label="Server" asc="server-asc" desc="server-desc" bind:sortBy then={() => (page = 1)} />
                    <SortHeader label="Created" asc="created-asc" desc="created-desc" first="desc" bind:sortBy then={() => (page = 1)} />
                    <SortHeader label="Description" asc="description-asc" desc="description-desc" bind:sortBy then={() => (page = 1)}
                        class="project-description" />
                    <span class="text-right">Actions</span>
                </div>

                {#each paginatedProjects as project (project.uuid)}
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
                    {summary} bind:page {totalPages} onpagesize={setPageSize}
                    storageKey="coolify.page-size.projects" options={[12, 24, 48, 96]} />
            </div>

            <div style:display={filteredProjects.length === 0 ? null : 'none'}
                class="flex min-h-52 flex-col items-center justify-center rounded-xl border border-neutral-200 bg-white px-6 text-center dark:border-white/[0.08] dark:bg-white/[0.05]">
                <Reicon name="search" class="mb-3 size-6 text-neutral-300 dark:text-fg-faint" />
                <p class="text-[13px] font-medium">No matching projects</p>
                <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">
                    Try a different search.
                </p>
            </div>
        {/if}
    </div>
</div>
