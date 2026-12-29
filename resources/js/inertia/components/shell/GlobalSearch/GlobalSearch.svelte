<script lang="ts">
    // livewire/global-search.blade.php: the command palette (Cmd/Ctrl+K, "/", or the window event
    // open-global-search). It loads its items from Web\SearchController when it opens and filters them in the
    // browser. Typing "new" lists what the user can create; an application, database, or service then asks for
    // the server, destination, project, and environment (each step from Web\SearchController) and opens the
    // resource creation page.
    import { untrack } from 'svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { trapFocus } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';
    import { visit } from '@/lib/shell.svelte';
    import { toast } from '@/lib/toast';
    import type { PrivateKeyCreateProps } from '@/components/security/PrivateKeyCreateForm.svelte';
    import type { CreateSourceFormProps } from '@/components/source/CreateSourceForm.svelte';
    import type { CreateStorageProps, PrivateKeyOption } from '@/components/storage/CreateForm.svelte';
    import CreateDialog from './CreateDialog.svelte';
    import NewProjectForm from './NewProjectForm.svelte';
    import NewTeamForm from './NewTeamForm.svelte';
    import {
        exactMatchItem,
        filterCreatable,
        groupByCategory,
        loadCreateForm,
        loadDestinations,
        loadEnvironments,
        loadIndex,
        loadProjects,
        loadServers,
        postJson,
        searchResults as findResults,
        typeBadge,
        type ClusterPages,
        type ClusterTarget,
        type CreatableItem,
        type DestinationOption,
        type NamedOption,
        type PageItem,
        type SearchIndex,
        type SearchItem,
        type ServerOption,
        type StepResult,
    } from './search';
    import { onPageChange, openUrl } from './submit';
    import { xShow } from './xShow';
    import { currentPageSearchItems, scrollToSettingsSection } from '../../../../page-globals.js';

    /** The "new resource" steps (the selection state of Livewire\GlobalSearch). */
    type Selection = {
        type: string;
        servers: ServerOption[];
        clusterTargets: ClusterTarget[];
        destinations: DestinationOption[];
        projects: NamedOption[];
        environments: NamedOption[];
        serverId: number | null;
        /** The chosen cluster or cluster server, instead of a Docker server and its destination. */
        clusterTarget: ClusterTarget | null;
        destinationUuid: string | null;
        projectUuid: string | null;
        flow: number;
    };

    let modalOpen = $state(false);
    let selectedIndex = $state(-1);
    let isLoadingInitialData = $state(false);
    let showLoadingSpinner = $state(false);
    let isPaletteTransitioning = $state(false);
    let allSearchableItems = $state<SearchItem[]>([]);
    let creatableItems = $state<CreatableItem[]>([]);
    let clusterPages = $state<ClusterPages>({});
    let urls = $state<SearchIndex['urls'] | null>(null);
    let developerCommandsEnabled = $state(false);
    let searchQuery = $state('');
    // Items of the open page: its sidebar pages and its sections. 'global' shows them
    // above the global results; 'page' shows only them. Tab switches the scope.
    let pageItems = $state<PageItem[]>([]);
    let scope = $state<'global' | 'page'>('global');
    let serverTimingHudEnabled = $state(localStorage.getItem('coolify.serverTimingHud.enabled') !== '0');
    let selection = $state<Selection | null>(null);
    /** wire:loading of selectServer, selectDestination, selectProject, selectEnvironment. */
    let selecting = $state(false);

    let root = $state<HTMLElement>();
    let panel = $state<HTMLElement>();
    let searchInput = $state<HTMLInputElement>();
    let spinnerTimer: ReturnType<typeof setTimeout> | undefined;
    let closeResetTimer: ReturnType<typeof setTimeout> | undefined;
    /** Bumped when the palette opens or the selection ends, so a late answer of an old flow is dropped. */
    let flow = 0;

    const fade = { enter: 'animate-in fade-in-0 duration-150', leave: 'animate-out fade-out-0 duration-100 fill-mode-forwards' };
    const zoom = {
        enter: 'animate-in fade-in-0 zoom-in-95 slide-in-from-top-2 duration-150',
        leave: 'animate-out fade-out-0 zoom-out-95 slide-out-to-top-2 duration-100 fill-mode-forwards',
    };

    const isSelectingResource = $derived(selection !== null);

    const showServerTimingCommand = $derived.by(() => {
        if (!developerCommandsEnabled) return false;
        const query = searchQuery.toLowerCase().trim();
        return query.length > 0 && ['server timing', 'timing hud', 'debug hud'].some((term) => term.includes(query) || query.includes(term));
    });

    const pageResults = $derived.by(() => {
        const query = searchQuery.toLowerCase().trim();
        if (scope !== 'page' && !query) {
            return [];
        }
        const results = pageItems.filter((item) => item.search_text.toLowerCase().includes(query));
        return scope === 'page' ? results : results.slice(0, 5);
    });

    const searchResults = $derived(
        scope === 'page' || searchQuery.length < 1 || isLoadingInitialData ? [] : findResults(allSearchableItems, clusterPages, searchQuery, urls?.vulnerabilities ?? null),
    );

    const filteredCreatableItems = $derived(
        scope === 'page' || searchQuery.length < 1 || isLoadingInitialData ? [] : filterCreatable(creatableItems, searchQuery),
    );

    const groupedCreatableItems = $derived(groupByCategory(filteredCreatableItems));

    const selectedResourceName = $derived(selection ? (creatableItems.find((item) => item.type === selection?.type)?.name ?? null) : null);

    function toggleServerTimingHud(): void {
        serverTimingHudEnabled = !serverTimingHudEnabled;
        localStorage.setItem('coolify.serverTimingHud.enabled', serverTimingHudEnabled ? '1' : '0');
        window.dispatchEvent(new CustomEvent('server-timing-hud-visibility-changed'));
        closeModal();
    }

    function setScope(next: 'global' | 'page'): void {
        scope = next;
        selectedIndex = -1;
        searchInput?.focus();
    }

    function toggleScope(): void {
        setScope(scope === 'page' ? 'global' : 'page');
    }

    // Mobile browsers (iOS Safari) open the keyboard only when focus happens inside the
    // tap handler. The palette is still hidden here, so focus a temporary input now and
    // move the focus to the search input when the palette shows. The keyboard stays open.
    function holdKeyboardFocus(): void {
        const holder = document.createElement('input');
        holder.setAttribute('aria-hidden', 'true');
        holder.style.cssText = 'position:fixed;top:0;left:0;width:1px;height:1px;opacity:0;font-size:16px;';
        document.body.appendChild(holder);
        holder.focus();
        setTimeout(() => holder.remove(), 1000);
    }

    function openPageItem(item: PageItem): void {
        closeModal();
        // A command of the page (star or unstar the current page, resources/js/starred-menu.js).
        if (item.action) {
            item.action();
            return;
        }
        if (item.element) {
            if (item.element.id) history.replaceState(null, '', '#' + item.element.id);
            scrollToSettingsSection(item.element);
            return;
        }

        const url = new URL(item.href, window.location.href);
        if (url.pathname === window.location.pathname && url.hash) {
            history.replaceState(null, '', url.hash);
            scrollToSettingsSection(url.hash.slice(1));
        } else {
            openUrl(url.href);
        }
    }

    function openModal(): void {
        clearTimeout(closeResetTimer);
        clearTimeout(spinnerTimer);
        holdKeyboardFocus();
        flow++;
        selection = null;
        selecting = false;
        modalOpen = true;
        selectedIndex = -1;
        isLoadingInitialData = true;
        showLoadingSpinner = false;
        searchQuery = '';
        pageItems = currentPageSearchItems();
        scope = 'global';
        // Only show the spinner when loading takes longer than 150ms, so fast (cached) loads do not flash the icon
        spinnerTimer = setTimeout(() => {
            if (isLoadingInitialData) showLoadingSpinner = true;
        }, 150);
        loadIndex()
            .then((index) => {
                allSearchableItems = index.searchable;
                creatableItems = index.creatable;
                clusterPages = index.clusterPages;
                urls = index.urls;
                developerCommandsEnabled = index.developerCommands;
                clearTimeout(spinnerTimer);
                isLoadingInitialData = false;
                showLoadingSpinner = false;
                setTimeout(() => searchInput?.focus(), 50);
            })
            .catch((error: Error) => {
                clearTimeout(spinnerTimer);
                toast('error', 'Error', error.message);
                modalOpen = false;
                isLoadingInitialData = false;
                showLoadingSpinner = false;
            });
    }

    function closeModal(): void {
        flow++;
        modalOpen = false;
        selectedIndex = -1;
        // Keep the palette content intact until the leave animation (100ms) ends,
        // otherwise the panel collapses to header height while it fades out
        clearTimeout(closeResetTimer);
        closeResetTimer = setTimeout(() => {
            isLoadingInitialData = false;
            showLoadingSpinner = false;
            searchQuery = '';
            allSearchableItems = [];
            isPaletteTransitioning = false;
        }, 150);
    }

    function visibleResults(): HTMLElement[] {
        return Array.from(root?.querySelectorAll<HTMLElement>('.search-result-item') ?? []).filter((item) => item.offsetParent !== null);
    }

    function navigateResults(direction: 'up' | 'down'): void {
        const results = visibleResults();
        if (results.length === 0) return;

        if (direction === 'down') {
            selectedIndex = Math.min(selectedIndex + 1, results.length - 1);
        } else {
            selectedIndex = Math.max(selectedIndex - 1, -1);
        }

        if (selectedIndex >= 0 && selectedIndex < results.length) {
            results[selectedIndex].focus();
            results[selectedIndex].scrollIntoView({ block: 'nearest' });
        } else if (selectedIndex === -1) {
            searchInput?.focus();
        }
    }

    /** x-init="preselectFirstResult()" of each selection step. */
    function preselectFirstResult(_node: HTMLElement): void {
        queueMicrotask(() => {
            const results = visibleResults();
            if (results.length === 0) {
                selectedIndex = -1;
                return;
            }
            selectedIndex = 0;
            results[0].focus();
            results[0].scrollIntoView({ block: 'nearest' });
        });
    }

    // ---- "new resource" (Livewire: navigateToResource and the select*/load* steps) ----

    function stepError(message: string): void {
        toast('error', 'Error', message);
    }

    /** A step answer; a refused step (403 without createAnyResource) is an empty list, as Livewire shows it. */
    async function step<T>(load: () => Promise<StepResult<T>>): Promise<StepResult<T>> {
        try {
            return await load();
        } catch {
            return { items: [] };
        }
    }

    async function chooseServer(draft: Selection, serverId: number): Promise<void> {
        draft.serverId = serverId;
        const result = await step(() => loadDestinations(serverId));
        if ('error' in result) return stepError(result.error);
        draft.destinations = result.items;
        if (result.items.length === 1) await chooseDestination(draft, result.items[0].uuid);
    }

    function chooseClusterTarget(draft: Selection, target: ClusterTarget): Promise<void> {
        draft.clusterTarget = target;
        return chooseProjects(draft);
    }

    function chooseDestination(draft: Selection, destinationUuid: string): Promise<void> {
        draft.destinationUuid = destinationUuid;
        return chooseProjects(draft);
    }

    async function chooseProjects(draft: Selection): Promise<void> {
        const result = await step(loadProjects);
        if ('error' in result) return stepError(result.error);
        draft.projects = result.items;
        if (result.items.length === 1) await chooseProject(draft, result.items[0].uuid);
    }

    async function chooseProject(draft: Selection, projectUuid: string): Promise<void> {
        draft.projectUuid = projectUuid;
        const result = await step(() => loadEnvironments(projectUuid));
        if ('error' in result) return stepError(result.error);
        draft.environments = result.items;
        if (result.items.length === 1) await chooseEnvironment(draft, result.items[0].uuid);
    }

    async function chooseEnvironment(draft: Selection, environmentUuid: string): Promise<void> {
        if (draft.flow !== flow || !modalOpen) return;
        if (!draft.projectUuid || (draft.clusterTarget === null && (draft.serverId === null || !draft.destinationUuid))) return;
        const current = flow;
        try {
            const result = await postJson('/choose', {
                type: draft.type,
                ...(draft.clusterTarget
                    ? { clusterTarget: { kind: draft.clusterTarget.kind, uuid: draft.clusterTarget.uuid } }
                    : { server: draft.serverId, destination: draft.destinationUuid }),
                project: draft.projectUuid,
                environment: environmentUuid,
            });
            if (current !== flow) return;
            if (!result.redirect) return stepError(result.message ?? 'Could not create the resource.');
            closeModal();
            openUrl(result.redirect);
        } catch (error) {
            if (current === flow) stepError(error instanceof Error ? error.message : 'Could not create the resource.');
        }
    }

    /** Runs steps on a copy of the selection and shows the result at once, as one Livewire request does. */
    async function advance(draft: Selection, run: (draft: Selection) => Promise<void>): Promise<void> {
        const current = flow;
        await run(draft);
        if (current === flow) {
            selection = draft;
        }
    }

    async function startSelection(type: string): Promise<void> {
        flow++;
        const draft: Selection = {
            type,
            servers: [],
            clusterTargets: [],
            destinations: [],
            projects: [],
            environments: [],
            serverId: null,
            clusterTarget: null,
            destinationUuid: null,
            projectUuid: null,
            flow,
        };
        await advance(draft, async (draft) => {
            const result = await loadServers(type).catch(() => ({ items: [], clusterTargets: [] }));
            draft.servers = result.items;
            draft.clusterTargets = result.clusterTargets;
            // Auto-select if only one server, and no cluster can be chosen instead
            if (draft.servers.length === 1 && draft.clusterTargets.length === 0) await chooseServer(draft, draft.servers[0].id);
        });
    }

    async function select(run: (draft: Selection) => Promise<void>): Promise<void> {
        if (!selection || selecting) return;
        selecting = true;
        await advance($state.snapshot(selection) as Selection, run);
        selecting = false;
    }

    // ---- the create dialogs with a form from another page (the lazy Livewire forms of the palette) ----
    type CreateForms = {
        storage: { create: CreateStorageProps; privateKeys: PrivateKeyOption[] };
        'private-key': { create: PrivateKeyCreateProps };
        source: { teamId: number; form: CreateSourceFormProps };
    };
    type CreateFormType = keyof CreateForms;
    const loadComponent = {
        storage: () => import('@/components/storage/CreateForm.svelte'),
        'private-key': () => import('@/components/security/PrivateKeyCreateForm.svelte'),
        source: () => import('@/components/source/CreateSourceForm.svelte'),
    };
    const createFormTypes = Object.keys(loadComponent) as CreateFormType[];
    type LoadedForms = {
        [K in CreateFormType]?: CreateForms[K] & { Component: Awaited<ReturnType<typeof loadComponent[K]>>['default'] };
    };
    let createOpen = $state<Record<CreateFormType, boolean>>({ storage: false, 'private-key': false, source: false });
    let createForms = $state<LoadedForms>({});
    const loadingCreateForms = new Set<CreateFormType>();

    // Fetch the component and its data together on first open. Keep the form until the page changes.
    $effect(() => {
        for (const type of createFormTypes) {
            if (createOpen[type] && untrack(() => !createForms[type]) && !loadingCreateForms.has(type)) {
                loadingCreateForms.add(type);
                Promise.all([loadComponent[type](), loadCreateForm<CreateForms[typeof type]>(type)])
                    .then(([{ default: Component }, form]) => (createForms = { ...createForms, [type]: { ...form, Component } }))
                    .catch(() => {
                        createOpen[type] = false;
                        toast('error', 'Error', 'Something went wrong.');
                    })
                    .finally(() => loadingCreateForms.delete(type));
            }
        }
    });
    $effect(() => onPageChange(() => (createForms = {})));

    function navigateToResource(type: string): Promise<void> | void {
        const item = creatableItems.find((creatable) => creatable.type === type);
        if (type === 'server') {
            closeModal();
            return openUrl(urls?.serverCreate ?? '/servers/new');
        }
        if (!item || !urls) {
            return;
        }
        // A page-based quick action
        if (item.route) {
            closeModal();
            return openUrl(type === 'cluster-server' ? urls.clusterServerCreate : urls.canvas);
        }
        // A dialog-based quick action
        if (item.component) {
            closeModal();
            setTimeout(() => window.dispatchEvent(new CustomEvent(`open-create-modal-${type}`)), 0);
            return;
        }
        if (item.resourceType) {
            return startSelection(type);
        }
    }

    function cancelResourceSelection(): void {
        flow++;
        selection = null;
        selecting = false;
    }

    function goBack(): void {
        if (!selection) return;
        // From Environment Selection → go back to Project (if multiple) or further
        if (selection.projectUuid !== null) {
            selection.projectUuid = null;
            if (selection.projects.length > 1) return;
        }
        // From Project Selection after a cluster target → go back to the target list
        if (selection.clusterTarget !== null) {
            selection.clusterTarget = null;
            return;
        }
        // From Project Selection → go back to Destination (if multiple) or further
        if (selection.destinationUuid !== null) {
            selection.destinationUuid = null;
            selection.projectUuid = null;
            if (selection.destinations.length > 1) return;
        }
        // From Destination Selection → go back to Server (if multiple) or cancel
        if (selection.serverId !== null) {
            selection.serverId = null;
            selection.destinationUuid = null;
            selection.projectUuid = null;
            if (selection.servers.length > 1 || selection.clusterTargets.length > 0) return;
        }
        // All previous steps were auto-selected, cancel entirely
        cancelResourceSelection();
    }

    function runPaletteTransition(callback: () => Promise<void> | void): Promise<void> {
        if (isPaletteTransitioning || selecting) return Promise.resolve();
        isPaletteTransitioning = true;
        return Promise.resolve(callback()).finally(() => {
            isPaletteTransitioning = false;
        });
    }

    // $watch('searchQuery')
    let previousQuery = '';
    $effect(() => {
        const value = searchQuery;
        // Match a command typed before the index arrived against the new choices.
        if (value && (isLoadingInitialData || !modalOpen)) return;
        untrack(() => {
            if (value === previousQuery) return;
            previousQuery = value;
            selectedIndex = -1;
            const trimmed = value.trim().toLowerCase();

            if (trimmed === '') {
                if (isSelectingResource) {
                    cancelResourceSelection();
                }
                return;
            }

            if (scope === 'global') {
                const matchingItem = exactMatchItem(creatableItems, trimmed);
                if (matchingItem) {
                    runPaletteTransition(() => navigateToResource(matchingItem.type));
                }
            }
        });
    });

    // x-trap.inert="modalOpen" (no .noscroll: the page keeps its scroll position and scrollbar).
    $effect(() => {
        if (!modalOpen || !panel) return;
        return trapFocus(panel, { noscroll: false });
    });

    // x-init: focus the input 100 ms after the palette opens.
    $effect(() => {
        if (!modalOpen) return;
        const timer = setTimeout(() => searchInput?.focus(), 100);
        return () => clearTimeout(timer);
    });

    $effect(() => {
        const onOpen = () => openModal();
        const onClose = () => closeModal();
        const slashKeyHandler = (e: KeyboardEvent) => {
            const target = e.target as HTMLElement | null;
            if (e.key === '/' && !['INPUT', 'TEXTAREA'].includes(target?.tagName ?? '')) {
                e.preventDefault();
                if (!modalOpen) {
                    openModal();
                } else {
                    // If modal is open, focus the input
                    searchInput?.focus();
                    selectedIndex = -1;
                }
            }
        };
        const cmdKHandler = (e: KeyboardEvent) => {
            if ((e.metaKey || e.ctrlKey) && e.key === 'k') {
                e.preventDefault();
                if (modalOpen) {
                    // If modal is open, focus the input instead of closing
                    searchInput?.focus();
                    selectedIndex = -1;
                } else {
                    openModal();
                }
            }
        };
        const escapeKeyHandler = (e: KeyboardEvent) => {
            if (e.key === 'Escape' && modalOpen) {
                // If search query is empty, close the modal
                if (!searchQuery) {
                    if (isSelectingResource) {
                        cancelResourceSelection();
                        setTimeout(() => searchInput?.focus(), 100);
                    } else {
                        // Close the modal if in main menu
                        closeModal();
                    }
                } else {
                    // If search query has text, just clear it
                    searchQuery = '';
                    setTimeout(() => searchInput?.focus(), 100);
                }
            }
        };
        // Capture phase, so the focus trap of the open palette does not move focus first
        const tabKeyHandler = (e: KeyboardEvent) => {
            if (e.key !== 'Tab' || !modalOpen || pageItems.length === 0) return;
            if (document.activeElement !== searchInput) return;
            e.preventDefault();
            e.stopImmediatePropagation();
            toggleScope();
        };
        const arrowKeyHandler = (e: KeyboardEvent) => {
            if (!modalOpen) return;
            if (e.key === 'ArrowDown') {
                e.preventDefault();
                navigateResults('down');
            } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                navigateResults('up');
            }
        };

        window.addEventListener('open-global-search', onOpen);
        window.addEventListener('closeSearchModal', onClose);
        document.addEventListener('keydown', slashKeyHandler);
        document.addEventListener('keydown', cmdKHandler);
        document.addEventListener('keydown', escapeKeyHandler);
        document.addEventListener('keydown', arrowKeyHandler);
        window.addEventListener('keydown', tabKeyHandler, true);
        return () => {
            window.removeEventListener('open-global-search', onOpen);
            window.removeEventListener('closeSearchModal', onClose);
            document.removeEventListener('keydown', slashKeyHandler);
            document.removeEventListener('keydown', cmdKHandler);
            document.removeEventListener('keydown', escapeKeyHandler);
            document.removeEventListener('keydown', arrowKeyHandler);
            window.removeEventListener('keydown', tabKeyHandler, true);
        };
    });

    function logoSrc(item: CreatableItem): string {
        const logo = item.logo ?? '';
        return logo.startsWith('http') ? logo : '/' + logo;
    }

    function logoFallback(event: Event, item: CreatableItem): void {
        const img = event.currentTarget as HTMLImageElement;
        if (item.logo_cdn_url && !img.dataset.cdnTried) {
            img.dataset.cdnTried = 'true';
            img.src = item.logo_cdn_url;
        } else if (item.logo_default_url && !img.dataset.defaultTried) {
            img.dataset.defaultTried = 'true';
            img.src = item.logo_default_url;
        }
    }

    /** An Inertia visit keeps the shell, so the palette closes itself; a click that opens a new tab leaves it open. */
    function closeOnPlainClick(event: MouseEvent): void {
        if (event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
            closeModal();
        }
    }

    const truncate = (text: string): string => (text.length > 80 ? text.substring(0, 80) + '...' : text);
</script>

{#snippet spinner()}
    <svg class="size-3.5 animate-spin shrink-0" viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="3"></circle>
        <path class="opacity-75" fill="currentColor"
            d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z">
        </path>
    </svg>
{/snippet}

{#snippet loading(text: string)}
    <!-- components/loading.blade.php -->
    <div class="inline-flex items-center justify-center gap-2 text-[13px] text-neutral-500 dark:text-fg-dim" role="status" aria-live="polite">
        <svg class="loading-indicator shrink-0 animate-spin size-4" viewBox="0 0 24 24" fill="none" aria-hidden="true">
            <circle class="opacity-20" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="2" />
            <path class="opacity-80" d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
        </svg>
        <span>{text}</span>
    </div>
{/snippet}

<!-- components/page-loading.blade.php, the placeholder of a lazy Livewire component (config livewire.lazy_placeholder). -->
{#snippet lazyPlaceholder()}
    <div class="inline-flex items-center justify-center">
        <div>Loading...</div>
        <svg class="loading-indicator w-4 h-4 mx-1 ml-3 animate-spin" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24">
            <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
            <path class="opacity-75" fill="currentColor"
                d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z">
            </path>
        </svg>
    </div>
{/snippet}

{#snippet chevron()}
    <svg class="command-palette-item-chevron" viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <path d="M9 5l7 7-7 7" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
    </svg>
{/snippet}

{#snippet stepHeader(title: string)}
    <div class="command-palette-step-header">
        <button type="button" onclick={() => runPaletteTransition(goBack)} class="command-palette-step-back" title="Back">
            <Reicon name="arrow-right" class="size-3.5 rotate-180" />
        </button>
        <div class="min-w-0">
            <div class="command-palette-step-title">{title}</div>
            {#if selectedResourceName}
                <div class="command-palette-step-subtitle">
                    for {selectedResourceName}
                </div>
            {/if}
        </div>
    </div>
{/snippet}

{#snippet option(name: string, meta: string | null | undefined, onclick: () => void)}
    <button type="button" {onclick} class="search-result-item command-palette-item">
        <div class="command-palette-item-main">
            <div class="command-palette-item-name">{name}</div>
            {#if meta}
                <div class="command-palette-item-meta">{meta}</div>
            {/if}
        </div>
        <Reicon name="arrow-right" class="command-palette-item-chevron" />
    </button>
{/snippet}

<div bind:this={root} use:portal>
    <!-- Command palette -->
    <div class={['fixed inset-0 z-99 flex items-start justify-center px-4 pt-[12vh]', modalOpen ? 'pointer-events-auto' : 'pointer-events-none']}>
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div use:xShow={{ shown: modalOpen, transition: fade }} onclick={() => closeModal()}
            class="absolute inset-0 w-full h-full bg-black/50 backdrop-blur-[2px]">
        </div>
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions, a11y_interactive_supports_focus -->
        <div bind:this={panel} use:xShow={{ shown: modalOpen, transition: zoom }} role="dialog" aria-modal="true" aria-label="Search"
            class="command-palette relative mx-auto" onclick={(event) => event.stopPropagation()}>

            <!-- Search input -->
            <div class="command-palette-header">
                <span class={['command-palette-header-icon', showLoadingSpinner && 'is-loading']}>
                    {#if !showLoadingSpinner}
                        <svg class="size-4" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                            <path fill-rule="evenodd" clip-rule="evenodd"
                                d="M16.489 17.5497C14.8753 18.922 12.7843 19.75 10.5 19.75C5.39137 19.75 1.25 15.6086 1.25 10.5C1.25 5.39137 5.39137 1.25 10.5 1.25C15.6086 1.25 19.75 5.39137 19.75 10.5C19.75 12.7843 18.922 14.8753 17.5497 16.489L22.5303 21.4697C22.8232 21.7626 22.8232 22.2374 22.5303 22.5303C22.2374 22.8232 21.7626 22.8232 21.4697 22.5303L16.489 17.5497ZM2.75 10.5C2.75 6.21979 6.21979 2.75 10.5 2.75C14.7802 2.75 18.25 6.21979 18.25 10.5C18.25 12.589 17.4235 14.485 16.0796 15.8788C16.0408 15.905 16.004 15.9353 15.9697 15.9697C15.9353 16.004 15.905 16.0408 15.8788 16.0796C14.485 17.4235 12.589 18.25 10.5 18.25C6.21979 18.25 2.75 14.7802 2.75 10.5Z"
                                fill="currentColor" />
                        </svg>
                    {:else}
                        <svg class="size-4 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                            <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="3"></circle>
                            <path class="opacity-75" fill="currentColor"
                                d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z">
                            </path>
                        </svg>
                    {/if}
                </span>
                <input type="text" bind:value={searchQuery} bind:this={searchInput}
                    placeholder={scope === 'page' ? 'Search this page…' : 'Search resources, paths, everything (type new for create)...'}
                    class="command-palette-input" autocomplete="off" spellcheck="false" />
                {#if pageItems.length > 0}
                    <div class="command-palette-scope" role="group" aria-label="Search scope"
                        title="Press Tab to switch between global search and this page">
                        <button type="button" onclick={() => setScope('global')} aria-pressed={scope === 'global'}
                            class="command-palette-scope-option">Global</button>
                        <button type="button" onclick={() => setScope('page')} aria-pressed={scope === 'page'}
                            class="command-palette-scope-option">This page</button>
                    </div>
                {/if}
            </div>

            <!-- Search results -->
            <div style:display={searchQuery.length >= 1 || scope === 'page' ? null : 'none'} class="command-palette-body relative">
                {#if developerCommandsEnabled}
                    <div style:display={showServerTimingCommand && !isSelectingResource ? null : 'none'} class="command-palette-section">
                        <div class="command-palette-group-label">Developer tools</div>
                        <button type="button" onclick={toggleServerTimingHud} class="search-result-item command-palette-item">
                            <div class="command-palette-item-main">
                                <div class="command-palette-item-title">
                                    <span class="command-palette-item-name">Toggle Server Timing HUD</span>
                                    <span class="command-palette-type-badge">{serverTimingHudEnabled ? 'Enabled' : 'Disabled'}</span>
                                </div>
                                <div class="command-palette-item-meta">
                                    {serverTimingHudEnabled ? 'Hide the local request timing overlay' : 'Show the local request timing overlay'}
                                </div>
                            </div>
                            <Reicon name="time-back" class="command-palette-item-chevron" />
                        </button>
                    </div>
                {/if}
                <div style:display={isPaletteTransitioning ? null : 'none'}
                    class="absolute inset-0 z-30 flex items-center justify-center bg-white/50 backdrop-blur-[2px] dark:bg-black/40">
                    {@render loading('Loading…')}
                </div>
                {#if selection}
                    {@const current = selection}
                    <!-- Resource selection flow -->
                    <div class="relative min-h-32">
                        <div class={['command-palette-section transition-all', selecting && 'pointer-events-none opacity-40 blur-[2px]']}>
                            {#if current.serverId === null && current.clusterTarget === null}
                                {@const hasClusterTargets = current.clusterTargets.length > 0}
                                <div use:preselectFirstResult>
                                    {@render stepHeader(hasClusterTargets ? 'Select a deployment target' : 'Select server')}
                                    {#if current.servers.length > 0 || hasClusterTargets}
                                        {#each current.clusterTargets as target (`${target.kind}-${target.uuid}`)}
                                            {@render option(target.name, target.description, () => select((draft) => chooseClusterTarget(draft, target)))}
                                        {/each}
                                        {#each current.servers as server (server.id)}
                                            {@render option(server.name, hasClusterTargets ? `Docker server${server.description ? ` · ${server.description}` : ''}` : server.description, () => select((draft) => chooseServer(draft, server.id)))}
                                        {/each}
                                    {:else}
                                        <div class="command-palette-status is-error">No servers available</div>
                                    {/if}
                                </div>
                            {/if}

                            {#if current.serverId !== null && current.destinationUuid === null}
                                <div use:preselectFirstResult>
                                    {@render stepHeader('Select destination')}
                                    {#if current.destinations.length > 0}
                                        {#each current.destinations as destination (destination.uuid)}
                                            {@render option(destination.name, `Network: ${destination.network}`, () => select((draft) => chooseDestination(draft, destination.uuid)))}
                                        {/each}
                                    {:else}
                                        <div class="command-palette-status is-error">No destinations available</div>
                                    {/if}
                                </div>
                            {/if}

                            {#if (current.destinationUuid !== null || current.clusterTarget !== null) && current.projectUuid === null}
                                <div use:preselectFirstResult>
                                    {@render stepHeader('Select project')}
                                    {#if current.projects.length > 0}
                                        {#each current.projects as project (project.uuid)}
                                            {@render option(project.name, project.description, () => select((draft) => chooseProject(draft, project.uuid)))}
                                        {/each}
                                    {:else}
                                        <div class="command-palette-status is-error">No projects available</div>
                                    {/if}
                                </div>
                            {/if}

                            {#if current.projectUuid !== null}
                                <div use:preselectFirstResult>
                                    {@render stepHeader('Select environment')}
                                    {#if current.environments.length > 0}
                                        {#each current.environments as environment (environment.uuid)}
                                            {@render option(environment.name, environment.description, () => select((draft) => chooseEnvironment(draft, environment.uuid)))}
                                        {/each}
                                    {:else}
                                        <div class="command-palette-status is-error">No environments available</div>
                                    {/if}
                                </div>
                            {/if}
                        </div>
                        <div class={['absolute inset-0 z-10 items-center justify-center bg-white/40 backdrop-blur-[1px] dark:bg-black/30', selecting ? 'flex' : 'hidden']}>
                            {@render loading('Loading selection…')}
                        </div>
                    </div>
                {/if}

                <div>
                    {#if pageResults.length > 0 && !isSelectingResource}
                        <div class="command-palette-section">
                            <div class="command-palette-group-label">This page</div>
                            {#each pageResults as item (item.key ?? item.href)}
                                <a href={item.element ? (item.element.id ? '#' + item.element.id : '#') : item.href}
                                    onclick={(event) => { event.preventDefault(); openPageItem(item); }}
                                    class="search-result-item command-palette-item">
                                    <div class="command-palette-item-main">
                                        <div class="command-palette-item-title">
                                            <span class="command-palette-item-name">{item.label}</span>
                                        </div>
                                        <div class="command-palette-item-meta">{item.breadcrumb}</div>
                                    </div>
                                    {@render chevron()}
                                </a>
                            {/each}
                        </div>
                    {/if}

                    {#if searchQuery.length >= 1 && searchResults.length > 0 && !isSelectingResource}
                        <div class="command-palette-section">
                            {#if filteredCreatableItems.length > 0 || pageResults.length > 0}
                                <div class="command-palette-group-label">Existing resources</div>
                            {/if}
                            {#each searchResults as result, index (index)}
                                <a href={result.link || '#'} use:visit onclick={closeOnPlainClick} class="search-result-item command-palette-item">
                                    <div class="command-palette-item-main">
                                        <div class="command-palette-item-title">
                                            <span class="command-palette-item-name">{result.name}</span>
                                            <span class="command-palette-type-badge"><span>{typeBadge(result)}</span></span>
                                        </div>
                                        {#if result.project && result.environment}
                                            <div class="command-palette-item-meta">
                                                <span>{result.project}</span> / <span>{result.environment}</span>
                                            </div>
                                        {/if}
                                        {#if result.description}
                                            <div class="command-palette-item-meta">{truncate(result.description)}</div>
                                        {/if}
                                    </div>
                                    {@render chevron()}
                                </a>
                            {/each}
                        </div>
                    {/if}

                    {#if filteredCreatableItems.length > 0 && !isSelectingResource}
                        <div>
                            {#each groupedCreatableItems as [categoryName, items] (categoryName)}
                                <div class="command-palette-section">
                                    <div class="command-palette-group-label">{categoryName}</div>
                                    {#each items as item (item.type)}
                                        <button type="button" onclick={() => runPaletteTransition(() => navigateToResource(item.type))}
                                            class="search-result-item command-palette-item">
                                            {#if item.logo}
                                                <div class="command-palette-item-icon">
                                                    <img src={logoSrc(item)} alt={item.name} onerror={(event) => logoFallback(event, item)}>
                                                </div>
                                            {:else}
                                                <div class="command-palette-item-icon is-create">
                                                    <svg class="size-3.5" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                                        <path d="M6 12H18" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                                                        <path d="M12 18V6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                                                    </svg>
                                                </div>
                                            {/if}
                                            <div class="command-palette-item-main">
                                                <div class="command-palette-item-title">
                                                    <span class="command-palette-item-name">{item.name}</span>
                                                    {#if item.amd_only}
                                                        <span class="command-palette-arch-badge" title="This service only supports AMD64/x86_64 architecture">
                                                            AMD only
                                                        </span>
                                                    {/if}
                                                    {#if item.arm_only}
                                                        <span class="command-palette-arch-badge" title="This service only supports ARM64/aarch64 architecture">
                                                            ARM only
                                                        </span>
                                                    {/if}
                                                    {#if item.outdated}
                                                        <span class="command-palette-arch-badge" title="The image of this service has not been updated in the last 2 months">
                                                            Outdated
                                                        </span>
                                                    {/if}
                                                    {#if item.quickcommand}
                                                        <span class="command-palette-quickcommand">{item.quickcommand.replace(/^\(type:\s*/i, '').replace(/\)$/, '')}</span>
                                                    {/if}
                                                </div>
                                                <div class="command-palette-item-meta">{item.description}</div>
                                            </div>
                                            {@render chevron()}
                                        </button>
                                    {/each}
                                </div>
                            {/each}
                        </div>
                    {/if}

                    {#if scope === 'global' && searchQuery.length >= 2 && pageResults.length === 0 && searchResults.length === 0 && filteredCreatableItems.length === 0 && !showServerTimingCommand && !isSelectingResource && !isLoadingInitialData}
                        <div class="command-palette-empty">
                            <p class="command-palette-empty-title">No results found</p>
                            <p class="command-palette-empty-desc">
                                Try different keywords, or type <span class="font-medium">new</span> to create a resource.
                            </p>
                        </div>
                    {/if}

                    {#if scope === 'page' && pageResults.length === 0}
                        <div class="command-palette-empty">
                            <p class="command-palette-empty-title">Nothing on this page</p>
                            <p class="command-palette-empty-desc">
                                Press <span class="font-medium">Tab</span> to search everything.
                            </p>
                        </div>
                    {/if}
                </div>
            </div>
        </div>
    </div>

    <!-- The create dialogs of the palette. -->
    <CreateDialog name="project" title="New project">
        <NewProjectForm />
    </CreateDialog>
    <CreateDialog name="team" title="New team">
        <NewTeamForm />
    </CreateDialog>
    <CreateDialog name="storage" title="New S3 storage" bind:open={createOpen.storage}>
        {#if createForms.storage}
            {@const CreateStorageForm = createForms.storage.Component}
            <CreateStorageForm create={createForms.storage.create} privateKeys={createForms.storage.privateKeys} onredirect={openUrl} />
        {:else}
            {@render lazyPlaceholder()}
        {/if}
    </CreateDialog>
    <CreateDialog name="private-key" title="New private key" bind:open={createOpen['private-key']}>
        {#if createForms['private-key']}
            {@const PrivateKeyCreateForm = createForms['private-key'].Component}
            <PrivateKeyCreateForm create={createForms['private-key'].create} onredirect={openUrl} />
        {:else}
            {@render lazyPlaceholder()}
        {/if}
    </CreateDialog>
    <CreateDialog name="source" title="New GitHub app" bind:open={createOpen.source}>
        {#if createForms.source}
            {@const CreateSourceForm = createForms.source.Component}
            <CreateSourceForm provider="github" teamId={createForms.source.teamId} form={createForms.source.form} />
        {:else}
            {@render lazyPlaceholder()}
        {/if}
    </CreateDialog>
</div>
