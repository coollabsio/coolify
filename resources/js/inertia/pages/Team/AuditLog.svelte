<script lang="ts">
    // livewire/team/audit-log.blade.php (App\Http\Controllers\Web\Team\TeamAuditLogController). The search, the filters,
    // the sort, the page size, and the page are query parameters; each change reloads `events`.
    import { slide } from 'svelte/transition';
    import TeamLayout, { type TeamLayoutProps } from '@/components/team/TeamLayout.svelte';
    import { visitWithQuery } from '@/components/team/queryVisit';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';

    type Filters = { search: string; action: string; source: string; sort: string; perPage: number };
    type AuditEvent = {
        id: number;
        actor: string;
        actorEmail: string | null;
        actorTokenName: string | null;
        description: string;
        event: string;
        source: string;
        action: string;
        createdAt: string;
        createdAtTitle: string;
        createdAtHuman: string;
        changes: { field: string; old: string; new: string }[] | null;
    };
    type Page<T> = { data: T[]; from: number; to: number; total: number; currentPage: number; lastPage: number };

    let { teamLayout, filters, actionOptions, events }: {
        teamLayout: TeamLayoutProps;
        filters: Filters;
        actionOptions: ListboxOption[];
        events: Page<AuditEvent>;
    } = $props();

    const defaults = { search: '', action: 'all', source: 'all', sort: 'time-desc', perPage: 25, page: 1 };
    let loading = $state(false);
    // svelte-ignore state_referenced_locally (the input keeps what the user types while requests run)
    let searchInput = $state(filters.search);
    // svelte-ignore state_referenced_locally
    let sortBy = $state(filters.sort);
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    $effect(() => () => clearTimeout(searchTimer));

    function load(changes: Partial<Filters & { page: number }>): void {
        visitWithQuery({ ...filters, page: 1, ...changes }, defaults, ['filters', 'events', 'actionOptions'], {
            onStart: () => (loading = true),
            onFinish: () => (loading = false),
        });
    }
    // wire:model.live.debounce.300ms="search"; updatedSearch() resets the page.
    function onSearchInput(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => load({ search: searchInput }), 300);
    }
    const setAction = (value: ListboxValue): void => load({ action: String(value) });
    const setSource = (value: ListboxValue): void => load({ source: String(value) });

    let expanded = $state<Record<number, boolean>>({});
</script>

<TeamLayout layout={teamLayout}>
    <div class="application-settings-form">
        <SettingsSection title="Audit log" description="Activity from the last 90 days for the current team." flush>
            <div class="flex flex-col gap-2 border-b border-neutral-200 p-3 sm:flex-row sm:items-center dark:border-white/[0.08]">
                <div class="relative min-w-0 flex-1 sm:max-w-sm">
                    <Reicon name="search"
                        class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input bind:value={searchInput} oninput={onSearchInput} type="search"
                        placeholder="Search activity" aria-label="Search activity"
                        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                </div>
                <div class="grid grid-cols-2 gap-2 sm:flex">
                    <div class="sm:w-36">
                        <Listbox id="action" value={filters.action} onchange={setAction} options={actionOptions} />
                    </div>
                    <div class="sm:w-36">
                        <Listbox id="source" value={filters.source} onchange={setSource} options={[
                            { value: 'all', label: 'All sources' },
                            { value: 'ui', label: 'Web UI' },
                            { value: 'api', label: 'API' },
                            { value: 'mcp', label: 'MCP' },
                            { value: 'webhook', label: 'Webhook' },
                        ]} />
                    </div>
                </div>
            </div>

            {#if events.data.length > 0}
                <div class="overflow-x-auto">
                    <div class={['data-table transition-opacity', loading && 'opacity-50 pointer-events-none']}>
                        <div class="grid min-w-[760px] grid-cols-[14rem_minmax(0,1fr)_12rem_9rem] gap-4 border-b border-neutral-200 px-4 py-2 text-[11px] font-medium uppercase tracking-wide text-neutral-500 dark:border-white/[0.07] dark:text-fg-faint">
                            <SortHeader label="Actor" asc="actor-asc" desc="actor-desc" bind:sortBy then={() => load({ sort: sortBy })} />
                            <SortHeader label="Activity" asc="activity-asc" desc="activity-desc" bind:sortBy then={() => load({ sort: sortBy })} />
                            <SortHeader label="Source" asc="source-asc" desc="source-desc" bind:sortBy then={() => load({ sort: sortBy })} />
                            <SortHeader label="Time" asc="time-asc" desc="time-desc" first="desc" bind:sortBy then={() => load({ sort: sortBy })} class="justify-self-end" />
                        </div>
                        {#each events.data as event (event.id)}
                            <div class="min-w-[760px] border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                                <div class="grid grid-cols-[14rem_minmax(0,1fr)_12rem_9rem] gap-4 px-4 py-3">
                                    <div class="min-w-0">
                                        <div class="truncate text-[12px] font-medium text-black dark:text-fg">
                                            {event.actor}
                                        </div>
                                        {#if event.actorEmail}
                                            <div class="truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                                {event.actorEmail}
                                            </div>
                                        {/if}
                                        {#if event.actorTokenName}
                                            <div class="truncate text-[11px] text-neutral-500 dark:text-fg-faint" title="Token: {event.actorTokenName}">
                                                Token: {event.actorTokenName}
                                            </div>
                                        {/if}
                                    </div>
                                    <div class="min-w-0">
                                        <div class="truncate text-[13px] font-medium text-black dark:text-fg">
                                            {event.description}
                                        </div>
                                        <div class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                            {event.event}
                                        </div>
                                        {#if event.changes}
                                            <button type="button" onclick={() => (expanded[event.id] = !expanded[event.id])}
                                                class="mt-1 text-[11px] font-medium text-accent hover:underline"
                                                aria-expanded={!!expanded[event.id]}>
                                                <span>{expanded[event.id] ? 'Hide changes' : 'View changes'}</span>
                                            </button>
                                        {/if}
                                    </div>
                                    <div class="flex items-center gap-2 text-[12px] text-neutral-500 dark:text-fg-dim">
                                        <span class="rounded-md bg-neutral-100 px-2 py-1 dark:bg-white/[0.06]">
                                            {event.source}
                                        </span>
                                        <span>{event.action}</span>
                                    </div>
                                    <time datetime={event.createdAt} title={event.createdAtTitle}
                                        class="self-center text-right text-[11px] text-neutral-500 dark:text-fg-faint">
                                        {event.createdAtHuman}
                                    </time>
                                </div>
                                {#if event.changes && expanded[event.id]}
                                    <div transition:slide={{ duration: 200 }}
                                        class="border-t border-neutral-200 bg-neutral-50 px-4 py-3 dark:border-white/[0.07] dark:bg-white/[0.02]">
                                        <div class="grid grid-cols-[12rem_minmax(0,1fr)_minmax(0,1fr)] gap-4 pb-2 text-[10px] font-medium uppercase tracking-wide text-neutral-500 dark:text-fg-faint">
                                            <span>Field</span>
                                            <span>Previous value</span>
                                            <span>New value</span>
                                        </div>
                                        {#each event.changes as change, index (index)}
                                            <div class="grid grid-cols-[12rem_minmax(0,1fr)_minmax(0,1fr)] gap-4 border-t border-neutral-200 py-2 text-[12px] dark:border-white/[0.07]">
                                                <span class="font-medium text-black dark:text-fg">{change.field}</span>
                                                <span class="break-words whitespace-pre-wrap text-neutral-600 dark:text-fg-dim">{change.old}</span>
                                                <span class="break-words whitespace-pre-wrap text-neutral-600 dark:text-fg-dim">{change.new}</span>
                                            </div>
                                        {/each}
                                    </div>
                                {/if}
                            </div>
                        {/each}
                    </div>
                </div>

                <TablePagination from={events.from} to={events.to} total={events.total} currentPage={events.currentPage}
                    lastPage={events.lastPage} {loading}
                    onprevious={() => load({ page: events.currentPage - 1 })} onnext={() => load({ page: events.currentPage + 1 })}>
                    {#snippet pageSize()}
                        <PageSizeSelect storageKey="coolify.page-size.audit-log"
                            onapply={(size) => { if (size !== filters.perPage) load({ perPage: size }); }} />
                    {/snippet}
                </TablePagination>
            {:else}
                <Empty title="No activity found" description="Team actions will appear here as they happen." iconName="time-back" size="sm" />
            {/if}
        </SettingsSection>
    </div>
</TeamLayout>
