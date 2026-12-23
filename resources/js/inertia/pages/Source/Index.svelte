<script lang="ts">
    // source/all.blade.php (Livewire\Source\Index; App\Http\Controllers\Web\Source\SourceController): the git
    // sources of the current team, as a table or a grid, and the "New source" menu with its create dialogs.
    import { anchorMenu } from '@/lib/anchorMenu';
    import { tick } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import GitIcon from '@/components/resource/GitIcon.svelte';
    import CreateSourceForm, { type CreateSourceFormProps, type SourceProvider } from '@/components/source/CreateSourceForm.svelte';
    import { clickOutside } from '@/lib/shell.svelte';

    type Source = { key: string; provider: SourceProvider; name: string; organization: string | null; isConnected: boolean; url: string };
    type ViewMode = 'table' | 'grid';

    let { sources, create }: {
        sources: Source[];
        /** @can('createAnyResource'): the forms of the "New source" menu. */
        create: ({ teamId: number } & Record<SourceProvider, CreateSourceFormProps>) | null;
    } = $props();

    const morph: Record<SourceProvider, string> = { github: 'App\\Models\\GithubApp', gitlab: 'App\\Models\\GitlabApp', gitea: 'App\\Models\\GiteaApp' };
    // The provider of the grid subtitle and the table; `$items` of the Blade view says "Gitea / Forgejo".
    const providerName: Record<SourceProvider, string> = { github: 'GitHub', gitlab: 'GitLab', gitea: 'Gitea' };
    const menu: [SourceProvider, string][] = [
        ['github', 'GitHub App'],
        ['gitlab', 'GitLab App'],
        ['gitea', 'Gitea / Forgejo App'],
    ];

    const viewModeKey = 'coolify-sources-view';
    let viewMode = $state<ViewMode>(localStorage.getItem(viewModeKey) === 'grid' ? 'grid' : 'table');
    let search = $state('');
    // Blade: x-model.debounce.150ms (livewire/shared/list-search-controls.blade.php).
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(event: Event & { currentTarget: HTMLInputElement }): void {
        const value = event.currentTarget.value;
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (search = value), 150);
    }
    $effect(() => () => clearTimeout(searchTimer));

    const query = $derived(search.trim().toLowerCase());
    const matches = (values: (string | null)[]): boolean => !query || values.some((value) => String(value || '').toLowerCase().includes(query));
    // The status that the search finds: "Setup incomplete" also for the "Setup required" badge of the grid.
    const searchStatus = (source: Source): string => (source.isConnected ? 'Connected' : 'Setup incomplete');
    // x-show of each grid card and table row of the Blade view.
    const gridMatches = (source: Source): boolean =>
        matches(source.provider === 'gitea'
            ? [source.name, 'Gitea', 'Forgejo', source.organization, searchStatus(source)]
            : [source.name, providerName[source.provider], source.organization, searchStatus(source)]);
    const tableMatches = (source: Source): boolean => matches([source.name, providerName[source.provider], source.organization, searchStatus(source)]);
    // filteredItems of the Blade view (the "No matching sources" box).
    const filteredCount = $derived(
        sources.filter((source) => matches([source.name, source.provider === 'gitea' ? 'Gitea / Forgejo' : providerName[source.provider], source.organization, searchStatus(source)])).length,
    );

    function setViewMode(mode: ViewMode): void {
        viewMode = mode;
        localStorage.setItem(viewModeKey, mode);
    }

    const views: [ViewMode, string, string][] = [
        ['table', 'Table view', 'unordered-list'],
        ['grid', 'Grid view', 'grid'],
    ];

    // The "New source" menu: x-show with x-transition.origin.top.right. The panel stays in the DOM while it is
    // closed, so the dialogs inside it (teleported to <body>) stay open after a menu item closes the menu.
    let dropdownOpen = $state(false);
    let panelShown = $state(false);
    let panel = $state<HTMLDivElement>();
    $effect(() => {
        if (dropdownOpen) {
            void showPanel();
        } else {
            void hidePanel();
        }
    });

    async function showPanel(): Promise<void> {
        panelShown = true;
        await tick();
        panel?.getAnimations().forEach((animation) => animation.cancel());
        panel?.animate([{ opacity: 0, transform: 'scale(0.95)' }, { opacity: 1, transform: 'scale(1)' }], { duration: 150, easing: 'cubic-bezier(0.4, 0, 0.2, 1)' });
    }

    async function hidePanel(): Promise<void> {
        if (!panel || !panelShown) {
            return;
        }
        const animation = panel.animate([{ opacity: 1, transform: 'scale(1)' }, { opacity: 0, transform: 'scale(0.95)' }], { duration: 75, easing: 'cubic-bezier(0.4, 0, 0.2, 1)', fill: 'forwards' });
        await animation.finished.catch(() => {});
        if (!dropdownOpen) {
            panelShown = false;
            animation.cancel();
        }
    }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (dropdownOpen = false)} />

<div class="application-settings-form w-full">
    <header class="mb-5 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div class="min-w-0">
            <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">Sources</h1>
            <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                {sources.length} {sources.length === 1 ? 'Git source' : 'Git sources'} connected to your team
            </p>
        </div>
        {#if create}
            <div class="relative w-fit shrink-0" use:clickOutside={() => (dropdownOpen = false)}>
                <button type="button" onclick={() => (dropdownOpen = !dropdownOpen)}
                    class="button button-highlighted"
                    aria-haspopup="menu" aria-expanded={dropdownOpen}>
                    <Reicon name="plus" class="size-3.5" />
                    New source
                    <Reicon name="chevron-down" class="size-3 opacity-55" />
                </button>

                <div bind:this={panel} role="menu" style:display={panelShown ? null : 'none'} style:transform-origin="top right"
                    use:anchorMenu class="listbox-panel z-[90]! w-52! min-w-52!">
                    {#each menu as [provider, label] (provider)}
                        <ModalInput title="New {label}" closeOutside={false}>
                            {#snippet content()}
                                <button type="button" onclick={() => (dropdownOpen = false)}
                                    class="listbox-option justify-start! gap-2.5!" role="menuitem">
                                    <GitIcon class="w-6 h-6 size-3.5 shrink-0 opacity-70" git={morph[provider]} />
                                    {label}
                                </button>
                            {/snippet}
                            <CreateSourceForm {provider} teamId={create.teamId} form={create[provider]} />
                        </ModalInput>
                    {/each}
                </div>
            </div>
        {/if}
    </header>

    {#if sources.length === 0}
        <Empty title="No sources yet"
            description="Connect a Git provider to deploy applications directly from your repositories."
            iconName="sources" />
    {:else}
        <div>
            <!-- livewire/shared/list-search-controls.blade.php -->
            <div class="mb-4 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div class="w-full sm:max-w-sm">
                    <div class="table-search relative min-w-0 w-full">
                        <input type="search" placeholder="Search sources" aria-label="Search sources" value={search} oninput={onSearchInput}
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
                    {#each sources as source (source.key)}
                        <AppLink href={source.url} style={gridMatches(source) ? undefined : 'display: none;'}
                            class="group flex min-h-28 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:no-underline hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]">
                            <div class="flex items-start gap-3">
                                <div
                                    class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                    <GitIcon class="w-6 h-6 size-4" git={morph[source.provider]} />
                                </div>
                                <div class="min-w-0 flex-1">
                                    <h2 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">
                                        {source.name}
                                    </h2>
                                    <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                        {source.organization ? `${providerName[source.provider]} · ${source.organization}` : providerName[source.provider]}
                                    </p>
                                </div>
                            </div>

                            <div class="mt-auto pt-4">
                                {#if source.isConnected}
                                    <StatusBadge label="Connected" type="success" />
                                {:else}
                                    <StatusBadge label={source.provider === 'github' ? 'Setup incomplete' : 'Setup required'} type="warning" />
                                {/if}
                            </div>
                        </AppLink>
                    {/each}
                </div>
            {:else}
                <div class="overflow-x-auto rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                    <div class="grid min-w-[620px] grid-cols-[minmax(0,1fr)_minmax(10rem,.7fr)_9rem] border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint"><div>Source</div><div>Provider</div><div>Status</div></div>
                    {#each sources as source (source.key)}
                        <!-- x-show: a hidden row stays in the DOM, so the last visible row keeps its border (last:border-b-0). -->
                        <AppLink href={source.url} style={tableMatches(source) ? undefined : 'display: none;'} class="grid min-h-14 min-w-[620px] grid-cols-[minmax(0,1fr)_minmax(10rem,.7fr)_9rem] items-center border-b border-neutral-200 px-4 py-2.5 text-[12px] transition-colors last:border-b-0 hover:bg-neutral-50 hover:no-underline dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                            <div class="truncate font-semibold text-black dark:text-fg">{source.name}</div>
                            <div class="truncate text-neutral-500 dark:text-fg-dim">{source.organization ? `${providerName[source.provider]} · ${source.organization}` : providerName[source.provider]}</div>
                            <div><StatusBadge label={searchStatus(source)} type={source.isConnected ? 'success' : 'warning'} /></div>
                        </AppLink>
                    {/each}
                </div>
            {/if}
            {#if filteredCount === 0}
                <!-- livewire/shared/list-search-empty.blade.php -->
                <div class="flex min-h-52 flex-col items-center justify-center rounded-xl border border-neutral-200 bg-white px-6 text-center dark:border-white/[0.08] dark:bg-white/[0.05]">
                    <Reicon name="search" class="mb-3 size-6 text-neutral-300 dark:text-fg-faint" />
                    <p class="text-[13px] font-medium">No matching sources</p>
                    <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">Try a different search.</p>
                </div>
            {/if}
        </div>
    {/if}
</div>
