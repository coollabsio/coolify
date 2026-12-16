<script lang="ts">
    // livewire/storage/index.blade.php: the backup storages of the current team, as a table or a grid.
    import AppLink from '@/components/ui/AppLink.svelte';
    import CreateForm, { type CreateStorageProps, type PrivateKeyOption } from '@/components/storage/CreateForm.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';

    type Storage = { uuid: string; name: string; description: string; isUsable: boolean; url: string };
    type ViewMode = 'table' | 'grid';

    let { storages, canCreate, create, privateKeys }: {
        storages: Storage[];
        canCreate: boolean;
        create: CreateStorageProps | null;
        privateKeys?: PrivateKeyOption[];
    } = $props();

    const viewModeKey = 'coolify-s3-storages-view';
    let viewMode = $state<ViewMode>(localStorage.getItem(viewModeKey) === 'grid' ? 'grid' : 'table');
    let search = $state('');
    // Blade: x-model.debounce.150ms (livewire/shared/list-search-controls.blade.php). `search` follows the
    // input 150 ms after the last keystroke; the clear button sets it at once.
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(event: Event & { currentTarget: HTMLInputElement }): void {
        const value = event.currentTarget.value;
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (search = value), 150);
    }
    $effect(() => () => clearTimeout(searchTimer));

    const status = (storage: Storage): string => (storage.isUsable ? 'Connected' : 'Not usable');
    const query = $derived(search.trim().toLowerCase());
    const filteredStorages = $derived(
        query ? storages.filter((storage) => [storage.name, storage.description, status(storage)].some((value) => value.toLowerCase().includes(query))) : storages,
    );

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
            <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">Storage</h1>
            <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                {storages.length} {storages.length === 1 ? 'storage destination' : 'storage destinations'} for backups
            </p>
        </div>
        {#if canCreate && create}
            <div class="w-fit shrink-0">
                <Modal title="New Storage" closeOutside={false}>
                    {#snippet trigger()}
                        <button type="button"
                            class="button button-highlighted">
                            <Reicon name="plus" class="size-3.5" />
                            New storage
                        </button>
                    {/snippet}
                    <CreateForm {create} {privateKeys} />
                </Modal>
            </div>
        {/if}
    </header>

    {#if storages.length === 0}
        <Empty title="No storage yet"
            description="Add an S3-compatible, SFTP, FTPS, or WebDAV destination to store backups outside your servers."
            iconName="storages" />
    {:else}
        <div>
            <!-- livewire/shared/list-search-controls.blade.php -->
            <div class="mb-4 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div class="w-full sm:max-w-sm">
                    <div class="table-search relative min-w-0 w-full">
                        <input type="search" placeholder="Search storages" aria-label="Search storages" value={search} oninput={onSearchInput}
                            class="input w-full pl-8! h-8! rounded-lg! border-neutral-200! bg-white! py-0! pr-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint" />
                        <div class="pointer-events-none absolute inset-y-0 left-0 flex items-center pl-2.5">
                            <Reicon name="search" class="size-3.5 text-neutral-400 dark:text-fg-faint" />
                        </div>
                        {#if search}
                            <button onclick={() => { clearTimeout(searchTimer); search = ''; }} type="button"
                                class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                                aria-label="Clear search">
                                <Reicon name="x" class="size-3" />
                            </button>
                        {/if}
                    </div>
                </div>
                <!-- components/canvas-view-toggle.blade.php: an icon button that switches to the other view. -->
                <div class="view-toggle">
                    <span class="flex w-7.5 shrink-0">
                        {#each views as [mode, label, icon] (mode)}
                            {#if viewMode !== mode}
                                <button type="button" onclick={() => setViewMode(mode)}
                                    class="relative flex h-7.5 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-[12px] font-medium transition-colors text-neutral-400 hover:bg-neutral-100 hover:text-black dark:hover:text-white w-7.5 justify-center px-0!"
                                    title={label} aria-label={label}>
                                    <Reicon name={icon} class="size-3.5" />
                                </button>
                            {/if}
                        {/each}
                    </span>
                </div>
            </div>
            {#if viewMode === 'grid'}
                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    {#each filteredStorages as storage (storage.uuid)}
                        <AppLink href={storage.url}
                            class="group flex min-h-28 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:no-underline hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]">
                            <div class="flex items-start gap-3">
                                <div
                                    class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                    <Reicon name="storages" class="size-4" />
                                </div>
                                <div class="min-w-0 flex-1">
                                    <h2 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">
                                        {storage.name}
                                    </h2>
                                    <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                        {storage.description}
                                    </p>
                                </div>
                            </div>

                            <div class="mt-auto pt-4">
                                <StatusBadge label={status(storage)} type={storage.isUsable ? 'success' : 'error'} />
                            </div>
                        </AppLink>
                    {/each}
                </div>
            {:else}
                <div class="overflow-x-auto rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                    <div class="grid min-w-[620px] grid-cols-[minmax(0,1fr)_minmax(10rem,.8fr)_9rem] border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint"><div>Storage</div><div>Description</div><div>Status</div></div>
                    {#each filteredStorages as storage (storage.uuid)}
                        <AppLink href={storage.url} class="grid min-h-14 min-w-[620px] grid-cols-[minmax(0,1fr)_minmax(10rem,.8fr)_9rem] items-center border-b border-neutral-200 px-4 py-2.5 text-[12px] transition-colors last:border-b-0 hover:bg-neutral-50 hover:no-underline dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                            <div class="truncate font-semibold text-black dark:text-fg">{storage.name}</div>
                            <div class="truncate text-neutral-500 dark:text-fg-dim">{storage.description}</div>
                            <div><StatusBadge label={status(storage)} type={storage.isUsable ? 'success' : 'error'} /></div>
                        </AppLink>
                    {/each}
                </div>
            {/if}
            {#if filteredStorages.length === 0}
                <!-- livewire/shared/list-search-empty.blade.php -->
                <div class="flex min-h-52 flex-col items-center justify-center rounded-xl border border-neutral-200 bg-white px-6 text-center dark:border-white/[0.08] dark:bg-white/[0.05]">
                    <Reicon name="search" class="mb-3 size-6 text-neutral-300 dark:text-fg-faint" />
                    <p class="text-[13px] font-medium">No matching S3 storages</p>
                    <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">Try a different search.</p>
                </div>
            {/if}
        </div>
    {/if}
</div>
