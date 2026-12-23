<script lang="ts">
    // livewire/project/show.blade.php: the environments of a project, as a grid or a table, with search, sort, and paging
    // in the browser (the projectEnvironments() Alpine component of the view).
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import ClientPagination from '@/components/ui/ClientPagination.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';
    import NewEnvironmentForm from '@/components/project-show/NewEnvironmentForm.svelte';

    type Environment = {
        uuid: string;
        name: string;
        description: string | null;
        resourceCount: number;
        /** ListProjectEnvironments::configSyncSummary(): the coolify.json sync badge, null without a link. */
        config: { label: string; title: string; dotClass: string; href: string } | null;
        href: string;
        settingsHref: string | null;
        addResourceHref: string | null;
    };
    type ViewMode = 'table' | 'grid';

    let props: {
        project: { uuid: string; name: string; editUrl: string | null; listUrl: string; canvasUrl: string };
        environments: Environment[];
        viewMode: ViewMode;
        createEnvironmentUrl: string | null;
        listViewUrl: string;
    } = $props();
    const project = $derived(props.project);
    const environments = $derived(props.environments);

    let search = $state('');
    let sortBy = $state('default');
    // svelte-ignore state_referenced_locally (the remembered view when the page opened)
    let viewMode = $state<ViewMode>(props.viewMode);
    let page = $state(1);
    let pageSize = $state(12);

    const sortOptions = [
        { value: 'default', label: 'Default' },
        { value: 'name-asc', label: 'Name A–Z' },
        { value: 'name-desc', label: 'Name Z–A' },
        { value: 'resources-desc', label: 'Most resources' },
    ];

    // Blade: x-model.debounce.150ms="search" x-on:input="page = 1".
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(event: Event & { currentTarget: HTMLInputElement }): void {
        const value = event.currentTarget.value;
        page = 1;
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (search = value), 150);
    }
    $effect(() => () => clearTimeout(searchTimer));

    const sortValues: Record<string, (environment: Environment) => string | number> = {
        name: (environment) => environment.name,
        resources: (environment) => Number(environment.resourceCount),
        description: (environment) => environment.description || '',
    };

    const filteredEnvironments = $derived.by(() => {
        const query = search.trim().toLowerCase();
        const filtered = environments.filter((environment) => {
            const searchable = [environment.name, environment.description].filter(Boolean).join(' ').toLowerCase();
            return !query || searchable.includes(query);
        });

        const [column, direction] = sortBy.split('-');
        const sortValue = sortValues[column];
        // Default: the server order (production, staging, development, then by name).
        if (!sortValue) {
            return filtered;
        }
        const order = direction === 'desc' ? -1 : 1;
        const compare = (first: string | number, second: string | number): number =>
            typeof first === 'number' ? first - (second as number) : first.localeCompare(second as string);

        return filtered.sort((first, second) => order * compare(sortValue(first), sortValue(second)) || first.name.localeCompare(second.name));
    });
    const totalPages = $derived(Math.max(1, Math.ceil(filteredEnvironments.length / pageSize)));
    $effect(() => {
        if (page > totalPages) {
            page = totalPages;
        }
    });
    const currentPage = $derived(Math.min(page, totalPages));
    const paginatedEnvironments = $derived(filteredEnvironments.slice((currentPage - 1) * pageSize, currentPage * pageSize));
    const rangeStart = $derived(filteredEnvironments.length === 0 ? 0 : (currentPage - 1) * pageSize + 1);
    const rangeEnd = $derived(Math.min(currentPage * pageSize, filteredEnvironments.length));
    const summary = $derived(`${rangeStart}-${rangeEnd} of ${filteredEnvironments.length}`);

    // Blade: $wire.saveListView('project', mode) remembers the view in a cookie.
    function setViewMode(mode: ViewMode): void {
        viewMode = mode;
        page = 1;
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
        page = 1;
    }

    const views: [ViewMode, string, string][] = [
        ['table', 'Table view', 'unordered-list'],
        ['grid', 'Grid view', 'grid'],
    ];
    const hidden = (shown: unknown): string | undefined => (shown ? undefined : 'display: none;');
</script>

<div>
    <div class="w-full">
        <header class="mb-5 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div class="min-w-0">
                <div class="flex min-w-0 items-center gap-1.5">
                    <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">{project.name}</h1>
                    {#if project.editUrl}
                        <AppLink href={project.editUrl}
                            class="flex size-7 shrink-0 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                            title="Project settings"
                            aria-label="Open settings for {project.name}">
                            <Reicon name="settings" />
                        </AppLink>
                    {/if}
                </div>
                <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                    <span>{`${environments.length} ${environments.length === 1 ? 'environment' : 'environments'}`}</span>
                    in this project
                </p>
            </div>

            {#if props.createEnvironmentUrl}
                <div class="flex w-fit shrink-0 items-center gap-2">
                    <Modal title="New Environment">
                        {#snippet trigger()}
                            <button type="button"
                                class="button button-highlighted">
                                <Reicon name="plus" class="size-3.5" />
                                New environment
                            </button>
                        {/snippet}
                        <NewEnvironmentForm url={props.createEnvironmentUrl} />
                    </Modal>
                </div>
            {/if}
        </header>

        {#if environments.length === 0}
            <Empty title="No environments yet"
                description="Add an environment to start organizing this project's resources."
                iconName="layers" />
        {:else}
            <div class="mb-3 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div class="relative w-full sm:max-w-sm">
                    <Reicon name="search"
                        class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input value={search} oninput={onSearchInput} type="search"
                        placeholder="Search environments"
                        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                    <button style={hidden(search)} onclick={() => { clearTimeout(searchTimer); search = ''; page = 1; }} type="button"
                        class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                        aria-label="Clear search">
                        <span class="text-sm leading-none">×</span>
                    </button>
                </div>

                <div class="flex flex-wrap items-center gap-2">
                    <div class={viewMode === 'grid' ? '' : 'min-[641px]:hidden'}>
                        <TableDropdown panelClass="w-48!">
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

                    <!-- components/canvas-view-toggle.blade.php -->
                    <div class="view-toggle">
                        <span class="flex w-7.5 shrink-0">
                            {#each views as [mode, label, icon] (mode)}
                                <button type="button" onclick={() => setViewMode(mode)} style={hidden(viewMode !== mode)}
                                    class="relative flex h-7.5 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-[12px] font-medium transition-colors text-neutral-400 hover:bg-neutral-100 hover:text-black dark:hover:text-white w-7.5 justify-center px-0!"
                                    title={label} aria-label={label}>
                                    <Reicon name={icon} class="size-3.5" />
                                </button>
                            {/each}
                        </span>
                        <AppLink href={project.canvasUrl}
                            class="relative flex h-7.5 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-[12px] font-medium transition-colors text-neutral-400 hover:bg-neutral-100 hover:text-black dark:hover:text-white" title="Canvas view (experimental): see everything and how it connects">
                            <Reicon name="deploy-canvas" class="size-3.5" />
                            Canvas
                            <span
                                class="ml-0.5 inline-flex items-center rounded-full bg-coollabs px-1.5 py-px text-[10px] leading-4 font-semibold text-white">
                                Try it
                            </span>
                        </AppLink>
                    </div>
                </div>
            </div>

            <div style={hidden(viewMode === 'grid')}>
                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    {#each paginatedEnvironments as environment (environment.uuid)}
                        <article
                            class="group relative flex min-h-28 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]">
                            <AppLink href={environment.href} class="absolute inset-0 rounded-xl"
                                aria-label="Open {environment.name}"></AppLink>

                            <div class="flex items-start gap-3">
                                <div
                                    class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                    <Reicon name="layers" />
                                </div>
                                <div class="min-w-0 flex-1">
                                    <h2
                                        class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">{environment.name}</h2>
                                    <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">{environment.description || 'Environment'}</p>
                                </div>
                            </div>

                            <div class="mt-auto flex items-center justify-between gap-3 pt-4">
                                <div class="flex min-w-0 items-center gap-2.5">
                                    <p class="min-w-0 truncate text-[11px] text-neutral-500 dark:text-fg-dim">{`${environment.resourceCount} ${environment.resourceCount === 1 ? 'resource' : 'resources'}`}</p>
                                    {#if environment.config}
                                        <AppLink href={environment.config.href} title={environment.config.title}
                                            class="relative z-10 inline-flex shrink-0 items-center gap-1 rounded px-1 py-0.5 text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg">
                                            <Reicon name="file-content" class="size-3.5" />
                                            <span class="size-1.5 rounded-full {environment.config.dotClass}"></span>
                                            <span class="sr-only">{environment.config.title}</span>
                                        </AppLink>
                                    {/if}
                                </div>

                                <div class="relative z-10 flex shrink-0 items-center gap-0.5">
                                    <AppLink style={hidden(environment.addResourceHref)} href={environment.addResourceHref as string}
                                        class="flex size-7.5 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                                        title="Add resource" aria-label="Add resource to {environment.name}">
                                        <Reicon name="plus" class="size-3" />
                                    </AppLink>
                                    <AppLink style={hidden(environment.settingsHref)} href={environment.settingsHref as string}
                                        class="flex size-7.5 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                                        title="Environment settings"
                                        aria-label="Open settings for {environment.name}">
                                        <Reicon name="settings" class="size-3" />
                                    </AppLink>
                                </div>
                            </div>
                        </article>
                    {/each}
                </div>
                <ClientPagination total={filteredEnvironments.length} show={filteredEnvironments.length > 0}
                    class="mt-3 rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]"
                    {summary} bind:page {totalPages} onpagesize={setPageSize}
                    storageKey="coolify.page-size.project-environments" options={[12, 24, 48, 96]} />
            </div>

            <div style={hidden(viewMode === 'table')}
                class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                <div
                    class="environments-table-grid border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <SortHeader label="Environment" asc="name-asc" desc="name-desc" bind:sortBy then={() => (page = 1)} />
                    <SortHeader label="Resources" asc="resources-asc" desc="resources-desc" first="desc" bind:sortBy then={() => (page = 1)}
                        class="environment-resource-count" />
                    <SortHeader label="Description" asc="description-asc" desc="description-desc" bind:sortBy then={() => (page = 1)}
                        class="environment-description" />
                    <span class="text-right">Actions</span>
                </div>

                {#each paginatedEnvironments as environment (environment.uuid)}
                    <div
                        class="environments-table-grid group relative min-h-14 items-center border-b border-neutral-200 px-4 py-2.5 transition-colors last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                        <AppLink href={environment.href} class="absolute inset-0"
                            aria-label="Open {environment.name}"></AppLink>
                        <div class="flex min-w-0 items-center gap-3">
                            <div
                                class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-dim">
                                <Reicon name="layers" />
                            </div>
                            <AppLink href={environment.href}
                                class="relative truncate text-[13px] font-semibold text-black hover:underline dark:text-fg">{environment.name}</AppLink>
                            {#if environment.config}
                                <span title={environment.config.title}
                                    class="inline-flex min-w-0 items-center gap-1.5 text-[11px] text-neutral-500 dark:text-fg-dim shrink">
                                    <span class="size-1.5 shrink-0 rounded-full {environment.config.dotClass}"></span>
                                    <span class="truncate">{environment.config.label}</span>
                                </span>
                            {/if}
                        </div>

                        <div class="environment-resource-count text-[12px] text-neutral-600 dark:text-fg-dim">{environment.resourceCount}</div>
                        <p class="environment-description truncate text-[12px] text-neutral-500 dark:text-fg-dim">{environment.description || '-'}</p>

                        <div class="relative flex items-center justify-end gap-0.5">
                            <AppLink style={hidden(environment.addResourceHref)} href={environment.addResourceHref as string}
                                class="flex size-7 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                                title="Add resource" aria-label="Add resource to {environment.name}">
                                <Reicon name="plus" class="size-3.5" />
                            </AppLink>
                            <AppLink style={hidden(environment.settingsHref)} href={environment.settingsHref as string}
                                class="flex size-7 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                                title="Environment settings"
                                aria-label="Open settings for {environment.name}">
                                <Reicon name="settings" class="size-3.5" />
                            </AppLink>
                        </div>
                    </div>
                {/each}
                <ClientPagination total={filteredEnvironments.length} show={filteredEnvironments.length > 0}
                    {summary} bind:page {totalPages} onpagesize={setPageSize}
                    storageKey="coolify.page-size.project-environments" options={[12, 24, 48, 96]} />
            </div>

            <div style={hidden(filteredEnvironments.length === 0)}
                class="flex min-h-52 flex-col items-center justify-center rounded-xl border border-neutral-200 bg-white px-6 text-center dark:border-white/[0.08] dark:bg-white/[0.05]">
                <Reicon name="search" class="mb-3 size-6 text-neutral-300 dark:text-fg-faint" />
                <p class="text-[13px] font-medium">No matching environments</p>
                <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">
                    Try a different search.
                </p>
            </div>
        {/if}
    </div>
</div>
