<script lang="ts">
    // livewire/destination/index.blade.php: the Docker network destinations of the usable servers of the team,
    // as a table or a grid.
    import CreateForm, { type CreateDestinationProps } from '@/components/destination/CreateForm.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';

    type Destination = { uuid: string; name: string; server: string; isSwarm: boolean; url: string };
    type ViewMode = 'table' | 'grid';

    let { destinations, create }: { destinations: Destination[]; create: CreateDestinationProps | null } = $props();

    const viewModeKey = 'coolify-destinations-view';
    // Blade: localStorage.getItem(...) || 'table'; any other stored value shows neither view, as on Livewire.
    let viewMode = $state<string>(localStorage.getItem(viewModeKey) || 'table');
    let search = $state('');
    // Blade: x-model.debounce.150ms (livewire/shared/list-search-controls.blade.php).
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(event: Event & { currentTarget: HTMLInputElement }): void {
        const value = event.currentTarget.value;
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (search = value), 150);
    }
    $effect(() => () => clearTimeout(searchTimer));

    const typeLabel = (destination: Destination): string => (destination.isSwarm ? 'Docker Swarm' : 'Standalone Docker');
    const query = $derived(search.trim().toLowerCase());
    const matches = (destination: Destination): boolean =>
        !query || [destination.name, destination.server, typeLabel(destination)].some((value) => value.toLowerCase().includes(query));
    const matchCount = $derived(destinations.filter(matches).length);

    function setViewMode(mode: ViewMode): void {
        viewMode = mode;
        localStorage.setItem(viewModeKey, mode);
    }

    const views: [ViewMode, string, string][] = [
        ['table', 'Table view', 'unordered-list'],
        ['grid', 'Grid view', 'grid'],
    ];
</script>

<div class="application-settings-form w-full">
    <header class="mb-5 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div class="min-w-0">
            <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">Destinations</h1>
            <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                {destinations.length} {destinations.length === 1 ? 'network endpoint' : 'network endpoints'}
            </p>
        </div>
        {#if create}
            <div class="w-fit shrink-0">
                <Modal title="New Destination">
                    {#snippet trigger()}
                        <button type="button"
                            class="button button-highlighted">
                            <Reicon name="plus" class="size-3.5" />
                            New destination
                        </button>
                    {/snippet}
                    <CreateForm {create} />
                </Modal>
            </div>
        {/if}
    </header>

    {#if destinations.length === 0}
        <Empty title="No destinations yet"
            description="Add a Docker network endpoint to choose where your resources are deployed."
            iconName="destinations" />
    {:else}
        <div>
            <!-- livewire/shared/list-search-controls.blade.php -->
            <div class="mb-4 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div class="w-full sm:max-w-sm">
                    <div class="table-search relative min-w-0 w-full">
                        <input type="search" placeholder="Search destinations" aria-label="Search destinations" value={search} oninput={onSearchInput}
                            class="input w-full pl-8! h-8! rounded-lg! border-neutral-200! bg-white! py-0! pr-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint" />
                        <div class="pointer-events-none absolute inset-y-0 left-0 flex items-center pl-2.5">
                            <Reicon name="search" class="size-3.5 text-neutral-400 dark:text-fg-faint" />
                        </div>
                        <button onclick={() => { clearTimeout(searchTimer); search = ''; }} type="button" style:display={search ? null : 'none'}
                            class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                            aria-label="Clear search">
                            <Reicon name="x" class="size-3" />
                        </button>
                    </div>
                </div>
                <!-- components/canvas-view-toggle.blade.php: an icon button that switches to the other view. -->
                <div class="view-toggle">
                    <span class="flex w-7.5 shrink-0">
                        {#each views as [mode, label, icon] (mode)}
                            <button type="button" onclick={() => setViewMode(mode)} style:display={viewMode !== mode ? null : 'none'}
                                class="relative flex h-7.5 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-[12px] font-medium transition-colors text-neutral-400 hover:bg-neutral-100 hover:text-black dark:hover:text-white w-7.5 justify-center px-0!"
                                title={label} aria-label={label}>
                                <Reicon name={icon} class="size-3.5" />
                            </button>
                        {/each}
                    </span>
                </div>
            </div>

            <div style:display={viewMode === 'grid' ? null : 'none'} class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                {#each destinations as destination (destination.uuid)}
                    <AppLink href={destination.url} style={matches(destination) ? undefined : 'display: none;'}
                        class="group flex min-h-28 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:no-underline hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]">
                        <div class="flex items-start gap-3">
                            <div
                                class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                <Reicon name="destinations" />
                            </div>
                            <div class="min-w-0 flex-1">
                                <h2 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">
                                    {destination.name}
                                </h2>
                                <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                    {destination.server}
                                </p>
                            </div>
                        </div>

                        <div class="mt-auto flex items-center gap-2 pt-4">
                            <StatusBadge label={typeLabel(destination)} type={destination.isSwarm ? 'warning' : 'success'} />
                        </div>
                    </AppLink>
                {/each}
            </div>
            <div style:display={viewMode === 'table' ? null : 'none'} class="overflow-x-auto rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                <div class="grid min-w-[620px] grid-cols-[minmax(0,1fr)_minmax(10rem,.7fr)_10rem] border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <div>Destination</div><div>Server</div><div>Type</div>
                </div>
                {#each destinations as destination (destination.uuid)}
                    <AppLink href={destination.url} style={matches(destination) ? undefined : 'display: none;'}
                        class="grid min-h-14 min-w-[620px] grid-cols-[minmax(0,1fr)_minmax(10rem,.7fr)_10rem] items-center border-b border-neutral-200 px-4 py-2.5 text-[12px] transition-colors last:border-b-0 hover:bg-neutral-50 hover:no-underline dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                        <div class="truncate font-semibold text-black dark:text-fg">{destination.name}</div>
                        <div class="truncate text-neutral-500 dark:text-fg-dim">{destination.server}</div>
                        <div><StatusBadge label={typeLabel(destination)} type={destination.isSwarm ? 'warning' : 'success'} /></div>
                    </AppLink>
                {/each}
            </div>
            <!-- livewire/shared/list-search-empty.blade.php -->
            <div style:display={matchCount === 0 ? null : 'none'} class="flex min-h-52 flex-col items-center justify-center rounded-xl border border-neutral-200 bg-white px-6 text-center dark:border-white/[0.08] dark:bg-white/[0.05]">
                <Reicon name="search" class="mb-3 size-6 text-neutral-300 dark:text-fg-faint" />
                <p class="text-[13px] font-medium">No matching destinations</p>
                <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">Try a different search.</p>
            </div>
        </div>
    {/if}
</div>
