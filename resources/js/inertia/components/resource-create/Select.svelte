<script lang="ts" module>
    export type ServerOption = {
        id: number;
        name: string;
        description: string | null;
        isSwarm: boolean;
        onlyStandalone: boolean;
        standaloneDockers: { uuid: string; name: string; network: string }[];
        swarmDockers: { uuid: string; name: string }[];
    };

    export type SelectProps = {
        servers: ServerOption[];
        buildServers: { id: number; name: string; settingsUrl: string }[];
        onlyBuildServerAvailable: boolean;
        initialStep: { step: string; type: string; serverId: number; destination: string } | null;
    };

    type CatalogItem = {
        id: string;
        name: string;
        description?: string | null;
        slogan?: string | null;
        documentation?: string | null;
        logo?: string | null;
        logoDark?: string | null;
        logo_dark?: string | null;
        logo_cdn_url?: string | null;
        logo_default_url?: string | null;
        docsSlug?: string;
        templateLastUpdated?: string | null;
        website?: string | null;
        category?: string | null;
        amd_only?: boolean;
        arm_only?: boolean;
        outdated?: boolean;
        experimental?: boolean;
    };

    export type Catalog = {
        serviceTemplatesLastUpdated: string | null;
        services: CatalogItem[];
        categories: string[];
        gitBasedApplications: CatalogItem[];
        dockerBasedApplications: CatalogItem[];
        databases: CatalogItem[];
    };
</script>

<script lang="ts">
    // livewire/project/new/select.blade.php: the resource picker (searchResources() of the view), then the server, the
    // destination, and the PostgreSQL or Redis image (Livewire\Project\New\Select). The choice goes to
    // ResourceCreateController::choose(), which returns the resource URL or the next setup page.
    import { router } from '@inertiajs/svelte';
    import { tick } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import ExperimentalBadge from '@/components/ui/ExperimentalBadge.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import DeprecatedBadge from '@/components/ui/DeprecatedBadge.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import SkeletonCards from '@/components/ui/skeleton/Cards.svelte';
    import SkeletonList from '@/components/ui/skeleton/List.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { alpineFade } from '@/lib/transitions';
    import { openPage, post } from './api';
    import DatabaseImageStep from './DatabaseImageStep.svelte';

    let { select, catalog, urls }: { select: SelectProps; catalog: Catalog | undefined; urls: Record<string, string> } = $props();

    const DATABASE_TYPES = ['postgresql', 'mysql', 'mariadb', 'redis', 'keydb', 'dragonfly', 'clickhouse', 'influxdb', 'mongodb', 'sqlite'];
    const IMAGE_STEPS: Record<string, string> = { postgresql: 'select-postgresql-type', redis: 'select-redis-type' };

    // svelte-ignore state_referenced_locally (the step of the global search link when the page opened)
    let step = $state(select.initialStep?.step ?? 'type');
    // svelte-ignore state_referenced_locally
    let type = $state(select.initialStep?.type ?? '');
    // svelte-ignore state_referenced_locally
    let serverId = $state<number | null>(select.initialStep?.serverId ?? null);
    // svelte-ignore state_referenced_locally
    let destinationUuid = $state(select.initialStep?.destination ?? '');
    let servers = $state<ServerOption[]>([]);
    const server = $derived(servers.find((item) => item.id === serverId) ?? select.servers.find((item) => item.id === serverId) ?? null);
    let busy = false;

    // searchResources()
    let search = $state('');
    let resourceType = $state('all');
    const resourceTypeOptions = [
        { value: 'all', label: 'All resources' },
        { value: 'applications', label: 'Applications' },
        { value: 'databases', label: 'Databases' },
        { value: 'services', label: 'Services' },
    ];
    let viewMode = $state<'list' | 'grid'>(localStorage.getItem('new-resource-view') === 'grid' ? 'grid' : 'list');
    let categoryOpen = $state(false);
    let categorySearch = $state('');
    let selectedCategory = $state('');
    let loading = $state(false);
    let searchInput = $state<HTMLInputElement>();
    let categorySearchInput = $state<HTMLInputElement>();
    let categoryTrigger = $state<HTMLButtonElement>();
    const docLinkCache = $state<Record<string, string | null>>({});
    const docCheckInProgress = $state<Record<string, boolean>>({});

    const databaseLinks: Record<string, { docs: string; website: string }> = {
        postgresql: { docs: 'https://www.postgresql.org/docs/', website: 'https://www.postgresql.org/?ref=coolify.io' },
        mysql: { docs: 'https://dev.mysql.com/doc/', website: 'https://www.mysql.com/?ref=coolify.io' },
        mariadb: { docs: 'https://mariadb.com/kb/en/documentation/', website: 'https://mariadb.org/?ref=coolify.io' },
        redis: { docs: 'https://redis.io/docs/latest/', website: 'https://redis.io/?ref=coolify.io' },
        keydb: { docs: 'https://docs.keydb.dev/', website: 'https://keydb.dev/?ref=coolify.io' },
        dragonfly: { docs: 'https://www.dragonflydb.io/docs', website: 'https://www.dragonflydb.io/?ref=coolify.io' },
        mongodb: { docs: 'https://www.mongodb.com/docs/', website: 'https://www.mongodb.com/?ref=coolify.io' },
        clickhouse: { docs: 'https://clickhouse.com/docs', website: 'https://clickhouse.com/?ref=coolify.io' },
        influxdb: { docs: 'https://docs.influxdata.com/influxdb/v2/', website: 'https://www.influxdata.com/?ref=coolify.io' },
        sqlite: { docs: 'https://sqlite.org/docs.html', website: 'https://sqlite.org/?ref=coolify.io' },
    };

    const viewClasses = $derived(viewMode === 'list'
        ? {
            container: 'flex flex-col divide-y divide-neutral-200 overflow-hidden rounded-[calc(0.5rem-1px)] dark:divide-white/[0.07]',
            item: 'items-center gap-4 px-4 py-2.5 hover:bg-neutral-50 dark:hover:bg-white/[0.025]',
            logo: 'size-8 rounded-lg',
            header: 'flex-1 items-center! lg:w-64 lg:flex-none',
            description: 'hidden min-w-0 flex-1 truncate lg:block',
            footer: 'w-44 shrink-0 justify-end',
            action: '',
        }
        : {
            container: 'grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3',
            item: 'min-h-48 flex-col rounded-xl border border-neutral-200 bg-white p-4 hover:border-neutral-300 dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]',
            logo: 'size-11 rounded-xl',
            header: '',
            description: 'mt-3 line-clamp-2',
            footer: 'mt-auto border-t border-neutral-200 pt-3 dark:border-white/[0.07]',
            action: 'ml-auto',
        });

    function setViewMode(mode: 'list' | 'grid'): void {
        viewMode = mode;
        localStorage.setItem('new-resource-view', mode);
    }

    // The deferred `catalog` prop is Select::loadServices(); Reload asks for it again.
    $effect(() => {
        loading = catalog === undefined;
    });
    let focusedOnLoad = false;
    $effect(() => {
        if (catalog && !focusedOnLoad) {
            focusedOnLoad = true;
            tick().then(() => searchInput?.focus());
        }
    });
    function loadResources(): void {
        loading = true;
        router.reload({
            only: ['catalog'],
            onFinish: () => {
                loading = false;
                tick().then(() => searchInput?.focus());
            },
        });
    }

    function filterAndSort(items: CatalogItem[], isSort = true): CatalogItem[] {
        const searchLower = search.trim().toLowerCase();
        let filtered = Object.values(items);
        if (searchLower !== '') {
            filtered = filtered.filter((item) => item.name?.toLowerCase().includes(searchLower)
                || item.description?.toLowerCase().includes(searchLower)
                || item.slogan?.toLowerCase().includes(searchLower));
        }
        return isSort ? filtered.sort((a, b) => a.name.localeCompare(b.name)) : filtered;
    }
    const filteredGitBasedApplications = $derived(filterAndSort(catalog?.gitBasedApplications ?? [], false));
    const filteredDockerBasedApplications = $derived(filterAndSort(catalog?.dockerBasedApplications ?? [], false));
    const filteredDatabases = $derived(filterAndSort(catalog?.databases ?? [], false));
    const filteredServices = $derived.by(() => {
        const services = filterAndSort(catalog?.services ?? [], true);
        if (selectedCategory === '') {
            return services;
        }
        const category = selectedCategory.toLowerCase();
        return services.filter((service) => String(service.category ?? '').split(',').map((item) => item.trim().toLowerCase()).includes(category));
    });
    const categories = $derived(catalog?.categories ?? []);
    const visibleResourceCount = $derived.by(() => {
        const applicationCount = filteredGitBasedApplications.length + filteredDockerBasedApplications.length;
        if (resourceType === 'applications') return applicationCount;
        if (resourceType === 'databases') return filteredDatabases.length;
        if (resourceType === 'services') return filteredServices.length;
        return applicationCount + filteredDatabases.length + filteredServices.length;
    });

    function closeCategoryFilter(restoreFocus = false): void {
        if (!categoryOpen) return;
        categoryOpen = false;
        categorySearch = '';
        categorySearchInput?.blur();
        if (restoreFocus) {
            tick().then(() => categoryTrigger?.focus());
        }
    }

    function coolifyDocsUrl(service: CatalogItem): string {
        const baseName = service.docsSlug || service.name.toLowerCase().replace(/\s+/g, '-').replace(/-(with|without)-.+$/, '');
        return 'https://coolify.io/docs/services/' + baseName;
    }
    async function checkUrlExists(url: string | null | undefined): Promise<boolean> {
        if (!url) return false;
        try {
            return (await fetch(url, { method: 'HEAD' })).ok;
        } catch {
            // CORS error or network error - assume URL exists
            return true;
        }
    }
    async function resolveDocLink(service: CatalogItem): Promise<void> {
        const name = service.name;
        if (name in docLinkCache || docCheckInProgress[name]) return;
        docCheckInProgress[name] = true;
        const coolifyUrl = coolifyDocsUrl(service);
        if (await checkUrlExists(coolifyUrl)) {
            docLinkCache[name] = coolifyUrl;
        } else if (service.documentation && (await checkUrlExists(service.documentation))) {
            docLinkCache[name] = service.documentation;
        } else {
            docLinkCache[name] = null;
        }
        docCheckInProgress[name] = false;
    }

    // A dark logo that fails to load: the light one shows in both themes.
    let failedDarkLogos = $state<Record<string, boolean>>({});
    const darkLogo = (service: CatalogItem): boolean => !!service.logo_dark && !failedDarkLogos[service.id];

    function serviceLogoError(event: Event, service: CatalogItem): void {
        const image = event.currentTarget as HTMLImageElement;
        if (!image.dataset.cdnTried) {
            image.dataset.cdnTried = 'true';
            image.src = service.logo_cdn_url ?? '';
        } else if (!image.dataset.defaultTried) {
            image.dataset.defaultTried = 'true';
            image.src = service.logo_default_url ?? '';
        }
    }

    // Livewire $queryString (type, server_id, destination): the chosen step stays in the URL (and its other query, such
    // as ui=svelte), so a reload opens it again. A client-side visit keeps the page state and the Inertia page URL.
    function syncQueryString(): void {
        const url = new URL(window.location.href);
        const values: Record<string, string> = { type, server_id: serverId === null ? '' : String(serverId), destination: destinationUuid };
        for (const [key, value] of Object.entries(values)) {
            if (value) {
                url.searchParams.set(key, value);
            } else {
                url.searchParams.delete(key);
            }
        }
        if (url.href !== window.location.href) {
            router.replace({ url: url.pathname + url.search + url.hash, preserveScroll: true, preserveState: true });
        }
    }

    // Select::setType(), setServer(), setDestination(), whatToDoNext().
    let selecting = false;
    function chooseType(id: string): void {
        if (selecting) return;
        selecting = true;
        let chosen = id;
        if (!chosen.startsWith('one-click-service-')) {
            chosen = chosen.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '');
        }
        type = chosen;
        syncQueryString();
        const onlyStandalone = DATABASE_TYPES.includes(chosen) || chosen.startsWith('one-click-service') || chosen.startsWith('docker-compose-empty');
        servers = onlyStandalone ? select.servers.filter((item) => item.onlyStandalone) : select.servers;
        if (servers.length === 1 && select.buildServers.length === 0) {
            chooseServer(servers[0].id);
            return;
        }
        step = 'servers';
    }

    function chooseServer(id: number): void {
        const chosen = servers.find((item) => item.id === id);
        if (!chosen) return;
        serverId = chosen.id;
        syncQueryString();
        if (chosen.standaloneDockers.length + chosen.swarmDockers.length === 1) {
            chooseDestination((chosen.standaloneDockers[0] ?? chosen.swarmDockers[0]).uuid);
            return;
        }
        step = 'destinations';
    }

    function chooseDestination(uuid: string): void {
        if (busy) return;
        destinationUuid = uuid;
        if (IMAGE_STEPS[type]) {
            syncQueryString();
            step = IMAGE_STEPS[type];
            return;
        }
        submitChoice(null);
    }

    async function submitChoice(databaseImage: string | null): Promise<boolean> {
        if (busy) return false;
        busy = true;
        const answer = await post<{ redirect?: string }>(urls.choose, {
            type,
            server_id: serverId,
            destination: destinationUuid,
            database_image: databaseImage,
        });
        if (answer.redirect) {
            openPage(answer.redirect);
            return true;
        }
        busy = false;
        selecting = false;
        return false;
    }

    const hidden = (shown: unknown): string | undefined => (shown ? undefined : 'display: none;');
</script>

<svelte:window onkeydown={(event) => {
    if (step === 'type' && event.key === '/' && !(event.target instanceof HTMLInputElement || event.target instanceof HTMLTextAreaElement)) {
        event.preventDefault();
        searchInput?.focus();
    }
}} />

{#snippet logoBox(item: CatalogItem)}
    {#if !item.logoDark}
        <img class="size-full object-contain" src={item.logo} alt="" />
    {:else}
        <span class="size-full">
            <img class="size-full object-contain block dark:hidden" src={item.logo} alt="" />
            <img class="size-full object-contain hidden dark:block" src={item.logoDark} alt="" />
        </span>
    {/if}
{/snippet}

{#snippet configure()}
    <span class={['button', viewClasses.action]}>
        Configure
        <Reicon name="arrow-right" class="size-3.5" />
    </span>
{/snippet}

{#snippet docsLink(href: string | null | undefined)}
    <a class="icon-button" title="Documentation" aria-label="Documentation" href={href ?? ""} target="_blank" rel="noopener noreferrer" onclick={(event) => event.stopPropagation()}>
        <Reicon name="documentation" />
    </a>
{/snippet}

{#snippet card(item: CatalogItem, typeId: string, header: import('svelte').Snippet, description: import('svelte').Snippet, footer: import('svelte').Snippet)}
    <!-- svelte-ignore a11y_no_noninteractive_element_to_interactive_role -->
    <article role="button" tabindex="0" aria-label={'Configure ' + item.name}
        onclick={() => chooseType(typeId)}
        onkeydown={(event) => {
            if (event.target === event.currentTarget && (event.key === 'Enter' || event.key === ' ')) {
                event.preventDefault();
                chooseType(typeId);
            }
        }}
        class={['group flex cursor-pointer transition-colors', viewClasses.item]}>
        {@render header()}
        {@render description()}
        <div class={['flex items-center gap-1.5', viewClasses.footer]}>
            {@render footer()}
        </div>
    </article>
{/snippet}

<div class="application-settings-form">
    {#if step === 'type'}
        <div>
            <SettingsSection title="Choose a resource" flush>
                {#snippet actions()}
                    <button type="button" class="button" disabled={loading} onclick={loadResources}>
                        <Reicon name="refresh" class="size-3.5" />
                        Reload
                    </button>
                {/snippet}
                <div class="flex flex-col gap-3 border-b border-neutral-200 p-4 dark:border-white/[0.08] sm:flex-row sm:items-center sm:justify-between">
                    <div class="relative min-w-0 flex-1">
                        <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                        <input autocomplete="off" bind:this={searchInput} bind:value={search} type="search"
                            placeholder="Search resources"
                            class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                    </div>

                    <div class="flex shrink-0 items-center gap-2">
                        <!-- Only the view that is not current shows, as an icon: the button switches to that view. -->
                        <div class="view-toggle w-fit">
                            {#each [['list', 'List view', 'unordered-list'], ['grid', 'Grid view', 'grid']] as const as [mode, viewLabel, icon] (mode)}
                                <button type="button" onclick={() => setViewMode(mode)}
                                    style={hidden(viewMode !== mode)} title={viewLabel}
                                    aria-label={viewLabel}
                                    class="relative flex h-7.5 w-7.5 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:hover:text-white">
                                    <Reicon name={icon} class="size-3.5" />
                                </button>
                            {/each}
                        </div>

                        <TableDropdown panelClass="w-48!">
                            {#snippet trigger(open)}
                                <button type="button" class="button" aria-haspopup="listbox" aria-expanded={open}>
                                    <Reicon name="filter" class="size-3.5" />
                                    Filter
                                </button>
                            {/snippet}
                            {#snippet children(close)}
                                <div class="px-2 py-1 text-[10px] font-semibold tracking-wide text-neutral-400 uppercase dark:text-fg-faint">
                                    Resource type
                                </div>
                                {#each resourceTypeOptions as option (option.value)}
                                    <button type="button" class="listbox-option" role="option"
                                        aria-selected={resourceType === option.value}
                                        onclick={() => {
                                            resourceType = option.value;
                                            close();
                                        }}>
                                        <span>{option.label}</span>
                                        <Reicon name="check" class={['size-3.5 text-black dark:text-fg', !(resourceType === option.value) && 'hidden']} />
                                    </button>
                                {/each}
                            {/snippet}
                        </TableDropdown>

                        <div class="relative w-48" use:clickOutside={() => closeCategoryFilter()}>
                            <button type="button" class="listbox-trigger" bind:this={categoryTrigger}
                                disabled={loading || categories.length === 0}
                                onclick={() => {
                                    categoryOpen = !categoryOpen;
                                    tick().then(() => categoryOpen && categorySearchInput?.focus());
                                }}
                                aria-haspopup="listbox" aria-controls="resource-category-options"
                                aria-expanded={categoryOpen}
                                title={selectedCategory === '' ? 'All categories' : selectedCategory}>
                                <span class="listbox-trigger-label capitalize">{selectedCategory === '' ? 'All categories' : selectedCategory}</span>
                                <svg class="size-3.5 shrink-0 opacity-60" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="m8 9 4-4 4 4m0 6-4 4-4-4" />
                                </svg>
                            </button>
                            {#if categoryOpen}
                                <!-- svelte-ignore a11y_interactive_supports_focus -->
                                <div id="resource-category-options" transition:alpineFade={{ duration: 120 }} role="listbox" aria-label="Service category"
                                    onkeydown={(event) => {
                                        if (event.key === 'Escape') {
                                            event.stopPropagation();
                                            closeCategoryFilter(true);
                                        }
                                    }}
                                    class="listbox-panel left-auto! right-0! z-[90]! min-w-56!">
                                    <div class="border-b border-neutral-200 p-2 dark:border-white/[0.08]">
                                        <input type="search" bind:this={categorySearchInput} bind:value={categorySearch}
                                            placeholder="Search categories"
                                            class="h-8! w-full rounded-md! border-neutral-200! bg-neutral-50! px-2.5! py-0! text-[12px]! shadow-none! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.04]! dark:text-fg!"
                                            onclick={(event) => event.stopPropagation()}>
                                    </div>
                                    <div class="max-h-60 overflow-auto p-1">
                                        <button type="button" class="listbox-option" role="option"
                                            aria-selected={selectedCategory === ''}
                                            onclick={() => {
                                                selectedCategory = '';
                                                categorySearch = '';
                                                categoryOpen = false;
                                            }}>
                                            <span>All categories</span>
                                            <Reicon name="check" class={['size-3.5 text-black dark:text-fg', !(selectedCategory === '') && 'hidden']} />
                                        </button>
                                        {#each categories.filter((category) => categorySearch === '' || category.toLowerCase().includes(categorySearch.toLowerCase())) as category (category)}
                                            <button type="button" class="listbox-option capitalize" role="option"
                                                aria-selected={selectedCategory === category}
                                                onclick={() => {
                                                    selectedCategory = category;
                                                    categorySearch = '';
                                                    categoryOpen = false;
                                                }}>
                                                <span class="truncate">{category}</span>
                                                <Reicon name="check" class={['size-3.5 text-black dark:text-fg', !(selectedCategory === category) && 'hidden']} />
                                            </button>
                                        {/each}
                                    </div>
                                </div>
                            {/if}
                        </div>
                    </div>
                </div>
            </SettingsSection>

            <!-- A full page load: the canvas uses the minimal layout. -->
            <a href={urls.canvas} style={hidden(search === '')}
                class="mt-6 flex items-center gap-4 rounded-xl border border-neutral-200 bg-white p-4 shadow-[0_1px_2px_rgb(0_0_0/0.05)] transition-colors hover:border-neutral-300 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent dark:border-white/[0.08] dark:bg-white/[0.05] dark:shadow-none dark:hover:border-white/[0.14]">
                <div class="flex size-11 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                    <Reicon name="deploy-canvas" class="size-5" />
                </div>
                <div class="min-w-0 flex-1">
                    <div class="flex items-center gap-2">
                        <h2 class="text-[14px]! leading-5! font-semibold! text-black! dark:text-fg!">Deploy canvas</h2>
                        <ExperimentalBadge />
                    </div>
                    <p class="mt-0.5 text-[12px] leading-5 text-neutral-600 dark:text-fg-dim">
                        Connect a server, a source, and its settings step by step, then deploy every resource at once.
                    </p>
                </div>
                <span class="button button-highlighted shrink-0 max-sm:hidden">
                    Try it
                    <Reicon name="arrow-right" class="size-3.5" />
                </span>
            </a>

            <div style={hidden(loading)} class="mt-6">
                <div style={hidden(viewMode === 'grid')}><SkeletonCards count={6} label="Loading resources" /></div>
                <div style={hidden(viewMode === 'list')} class="overflow-hidden rounded-xl border border-neutral-200 dark:border-white/[0.08]">
                    <SkeletonList rows={8} label="Loading resources" />
                </div>
            </div>
            <div style={hidden(!loading)} class="mt-6 flex flex-col gap-6">
                <section style={hidden((resourceType === 'all' || resourceType === 'applications') && (filteredGitBasedApplications.length > 0 || filteredDockerBasedApplications.length > 0))}
                    class="application-settings-section">
                    <div class="application-settings-section-header">
                        <div class="flex items-center gap-2">
                            <Reicon name="globe" class="text-neutral-400 dark:text-fg-faint" />
                            <h2>Applications</h2>
                        </div>
                    </div>
                    <div class={['application-settings-section-body', viewMode === 'list' && 'is-flush']}>
                        <div class={['text-left', viewClasses.container]}>
                            {#each filteredGitBasedApplications as application (application.name)}
                                {#snippet header()}
                                    <div class={['flex min-w-0 items-start gap-3', viewClasses.header]}>
                                        <div class={['flex shrink-0 items-center justify-center overflow-hidden border border-neutral-200 bg-neutral-50 dark:border-white/[0.08] dark:bg-white/[0.04]', viewClasses.logo]}>
                                            {@render logoBox(application)}
                                        </div>
                                        <div class="min-w-0 flex-1">
                                            <h3 class="truncate text-[13px] font-semibold text-black dark:text-fg">{application.name}</h3>
                                            <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">
                                                Git source
                                            </p>
                                        </div>
                                    </div>
                                {/snippet}
                                {#snippet description()}
                                    <p class={['text-[12px] leading-5 text-neutral-600 dark:text-fg-dim', viewClasses.description]}>{application.description}</p>
                                {/snippet}
                                {#snippet footer()}
                                    {@render docsLink(application.documentation)}
                                    {@render configure()}
                                {/snippet}
                                {@render card(application, application.id, header, description, footer)}
                            {/each}

                            {#each filteredDockerBasedApplications as application (application.name)}
                                {#snippet header()}
                                    <div class={['flex min-w-0 items-start gap-3', viewClasses.header]}>
                                        <div class={['flex shrink-0 items-center justify-center overflow-hidden border border-neutral-200 bg-neutral-50 dark:border-white/[0.08] dark:bg-white/[0.04]', viewClasses.logo]}>
                                            <img class="size-full object-contain" src={application.logo} alt="" />
                                        </div>
                                        <div class="min-w-0 flex-1">
                                            <h3 class="truncate text-[13px] font-semibold text-black dark:text-fg">{application.name}</h3>
                                            <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">
                                                Docker source
                                            </p>
                                        </div>
                                    </div>
                                {/snippet}
                                {#snippet description()}
                                    <p class={['text-[12px] leading-5 text-neutral-600 dark:text-fg-dim', viewClasses.description]}>{application.description}</p>
                                {/snippet}
                                {#snippet footer()}
                                    {@render docsLink(application.documentation)}
                                    {@render configure()}
                                {/snippet}
                                {@render card(application, application.id, header, description, footer)}
                            {/each}
                        </div>
                    </div>
                </section>

                <section style={hidden((resourceType === 'all' || resourceType === 'databases') && filteredDatabases.length > 0)}
                    class="application-settings-section">
                    <div class="application-settings-section-header">
                        <div class="flex items-center gap-2">
                            <Reicon name="database" class="text-neutral-400 dark:text-fg-faint" />
                            <h2>Databases</h2>
                        </div>
                    </div>
                    <div class={['application-settings-section-body', viewMode === 'list' && 'is-flush']}>
                        <div class={['text-left', viewClasses.container]}>
                            {#each filteredDatabases as database (database.id)}
                                {#snippet header()}
                                    <div class={['flex min-w-0 items-center gap-3', viewClasses.header]}>
                                        <div class={['flex shrink-0 items-center justify-center overflow-hidden border border-neutral-200 bg-neutral-50 dark:border-white/[0.08] dark:bg-white/[0.04]', viewClasses.logo]}>
                                            {#if database.logo}
                                                {@render logoBox(database)}
                                            {/if}
                                        </div>
                                        <div class="flex min-w-0 flex-1 items-center gap-2">
                                            <h3 class="truncate text-[13px] font-semibold text-black dark:text-fg">{database.name}</h3>
                                            {#if database.experimental}
                                                <ExperimentalBadge class="shrink-0" />
                                            {/if}
                                        </div>
                                    </div>
                                {/snippet}
                                {#snippet description()}
                                    <p class={['text-[12px] leading-5 text-neutral-600 dark:text-fg-dim', viewClasses.description]}>{database.description}</p>
                                {/snippet}
                                {#snippet footer()}
                                    {@render docsLink(databaseLinks[database.id]?.docs)}
                                    <a href={databaseLinks[database.id]?.website} target="_blank" rel="noopener noreferrer"
                                        class="icon-button" title="Website" aria-label="Website" onclick={(event) => event.stopPropagation()}>
                                        <Reicon name="globe" />
                                    </a>
                                    {@render configure()}
                                {/snippet}
                                {@render card(database, database.id, header, description, footer)}
                            {/each}
                        </div>
                    </div>
                </section>

                <section style={hidden((resourceType === 'all' || resourceType === 'services') && filteredServices.length > 0)}
                    class="application-settings-section">
                    <div class="application-settings-section-header">
                        <div class="flex items-center gap-2">
                            <Reicon name="layers" class="text-neutral-400 dark:text-fg-faint" />
                            <h2>Services</h2>
                        </div>
                        <div class="flex flex-wrap items-center gap-2">
                            <div style={hidden(catalog?.serviceTemplatesLastUpdated)} class="text-[11px] text-neutral-500 dark:text-fg-faint">
                                Updated <span>{catalog?.serviceTemplatesLastUpdated ?? ''}</span>
                            </div>
                        </div>
                    </div>
                    <div class={['application-settings-section-body', viewMode === 'list' && 'is-flush']}>
                        <div class={[viewMode === 'list' && 'px-4 pt-4']}>
                            <Callout type="info" title="Trademarks policy" class="mb-4">
                                The respective trademarks mentioned here are owned by the respective companies, and use of them
                                does not imply any affiliation or endorsement.
                            </Callout>
                        </div>

                        <div class={['text-left', viewClasses.container]}>
                            {#each filteredServices as service (service.name)}
                                {#snippet header()}
                                    <div class={['flex min-w-0 items-start gap-3', viewClasses.header]}>
                                        <div class={['flex shrink-0 items-center justify-center overflow-hidden border border-neutral-200 bg-neutral-50 dark:border-white/[0.08] dark:bg-white/[0.04]', viewClasses.logo]}>
                                            <img class={['h-full w-full object-contain p-2', darkLogo(service) && 'dark:hidden']} alt="" src={service.logo} onerror={(event) => serviceLogoError(event, service)} />
                                            {#if darkLogo(service)}
                                                <img class="hidden h-full w-full object-contain p-2 dark:block" alt="" src={service.logo_dark} onerror={() => (failedDarkLogos[service.id] = true)} />
                                            {/if}
                                        </div>
                                        <div class="min-w-0 flex-1">
                                            <h3 class="truncate text-[13px] font-semibold text-black dark:text-fg">{service.name}</h3>
                                            <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                                <span style={hidden(service.templateLastUpdated)}>Updated </span>
                                                <span>{service.templateLastUpdated || 'Template ready'}</span>
                                            </p>
                                        </div>
                                        <span style={hidden(service.amd_only || service.arm_only)}
                                            class="shrink-0 rounded-md border border-amber-300/50 bg-amber-50 px-1.5 py-0.5 text-[10px] font-medium text-amber-700 dark:border-warning/20 dark:bg-warning/10 dark:text-warning">{service.arm_only ? 'ARM only' : 'AMD only'}</span>
                                        <span style={hidden(service.outdated)}
                                            title="The image of this service has not been updated in the last 2 months"
                                            class="shrink-0 cursor-help rounded-md border border-amber-300/50 bg-amber-50 px-1.5 py-0.5 text-[10px] font-medium text-amber-700 dark:border-warning/20 dark:bg-warning/10 dark:text-warning">
                                            Outdated
                                        </span>
                                    </div>
                                {/snippet}
                                {#snippet description()}
                                    <p class={['text-[12px] leading-5 text-neutral-600 dark:text-fg-dim', viewClasses.description]}>{service.slogan || service.description || 'Deploy this service with a ready-to-use Coolify template.'}</p>
                                {/snippet}
                                {#snippet footer()}
                                    <a href={docLinkCache[service.name] || coolifyDocsUrl(service)} target="_blank"
                                        rel="noopener noreferrer" onmouseenter={() => resolveDocLink(service)} onclick={(event) => event.stopPropagation()}
                                        class={['icon-button', docCheckInProgress[service.name] && 'opacity-60']} title="Documentation" aria-label="Documentation">
                                        <Reicon name="documentation" />
                                    </a>
                                    <a style={hidden(service.website)} href={service.website}
                                        target="_blank" rel="noopener noreferrer" class="icon-button" title="Website" aria-label="Website" onclick={(event) => event.stopPropagation()}>
                                        <Reicon name="globe" />
                                    </a>
                                    {@render configure()}
                                {/snippet}
                                {@render card(service, 'one-click-service-' + service.id, header, description, footer)}
                            {/each}
                        </div>
                    </div>
                </section>
                <div style={hidden(visibleResourceCount === 0 && loading === false)}>
                    <Empty title="No resources found" description="Try a different search or resource type." iconName="layers" size="sm" />
                </div>
            </div>
        </div>
    {/if}
    {#if step === 'servers'}
        <SettingsSection title="Select a server" description="Choose the machine that will host this resource." flush>
            {#if select.onlyBuildServerAvailable}
                <Callout type="warning" title="No deployment server" class="m-4">
                    Only build servers are available. Add or reconfigure a server before continuing.
                    <AppLink class="font-medium underline" href={urls.servers}>Open
                        servers</AppLink>
                </Callout>
            {/if}
            <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                {#each servers as item (item.id)}
                    <button type="button" onclick={() => chooseServer(item.id)}
                        class="group flex min-h-14 w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-neutral-50 dark:hover:bg-white/[0.025]">
                        <span class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-dim">
                            <Reicon name="servers" />
                        </span>
                        <span class="min-w-0 flex-1">
                            <span class="block truncate text-[13px] font-semibold text-black dark:text-fg">
                                {item.name}
                            </span>
                            <span class="block truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                {item.description}
                            </span>
                        </span>
                        <StatusBadge type="success" status="Running" />
                    </button>
                {:else}
                    {#if select.buildServers.length === 0 && !select.onlyBuildServerAvailable}
                        <Empty title="No available servers" description="Validate a reachable server before creating this resource." iconName="servers" size="sm">
                            <AppLink class="button" href={urls.servers}>Open
                                servers</AppLink>
                        </Empty>
                    {/if}
                {/each}

                {#each select.buildServers as buildServer (buildServer.id)}
                    <div class="flex min-h-14 items-center gap-3 px-4 py-3 opacity-55">
                        <span class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-dim">
                            <Reicon name="servers" />
                        </span>
                        <span class="min-w-0 flex-1">
                            <span class="block truncate text-[13px] font-semibold text-black dark:text-fg">{buildServer.name}</span>
                            <span class="block text-[11px] text-neutral-500 dark:text-fg-faint">Build-only servers
                                cannot host resources.</span>
                        </span>
                        <StatusBadge status="Build only" />
                        <AppLink href={buildServer.settingsUrl} class="button">Settings</AppLink>
                    </div>
                {/each}
            </div>
        </SettingsSection>
    {/if}
    {#if step === 'destinations' && server}
        <SettingsSection title="Select a destination"
            description="Destinations separate resources by Docker network. Use the default destination when unsure." flush>
            <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                {#if server.isSwarm}
                    {#each server.swarmDockers as swarmDocker (swarmDocker.uuid)}
                        <button type="button" onclick={() => chooseDestination(swarmDocker.uuid)}
                            class="group flex min-h-14 w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-neutral-50 dark:hover:bg-white/[0.025]">
                            <span class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-dim">
                                <Reicon name="destinations" />
                            </span>
                            <span class="min-w-0 flex-1">
                                <span class="block truncate text-[13px] font-semibold text-black dark:text-fg">{swarmDocker.name}</span>
                                <span class="block text-[11px] text-neutral-500 dark:text-fg-faint">Docker Swarm
                                    destination</span>
                            </span>
                            <DeprecatedBadge />
                        </button>
                    {/each}
                {:else}
                    {#each server.standaloneDockers as standaloneDocker (standaloneDocker.uuid)}
                        <button type="button" onclick={() => chooseDestination(standaloneDocker.uuid)}
                            class="group flex min-h-14 w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-neutral-50 dark:hover:bg-white/[0.025]">
                            <span class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-dim">
                                <Reicon name="destinations" />
                            </span>
                            <span class="min-w-0 flex-1">
                                <span class="block truncate text-[13px] font-semibold text-black dark:text-fg">{standaloneDocker.name}</span>
                                <span class="block truncate text-[11px] text-neutral-500 dark:text-fg-faint">Network:
                                    {standaloneDocker.network}</span>
                            </span>
                            <StatusBadge type="success" status="Standalone Docker" />
                        </button>
                    {/each}
                {/if}
            </div>
        </SettingsSection>
    {/if}
    {#if step === 'select-postgresql-type' || step === 'select-redis-type'}
        <DatabaseImageStep kind={step === 'select-postgresql-type' ? 'postgresql' : 'redis'} onselect={submitChoice} />
    {/if}
</div>
