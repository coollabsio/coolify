<script lang="ts">
    // The What's New modal of livewire/settings-dropdown.blade.php. It opens once its data arrived, as the Livewire
    // modal renders after the openWhatsNewModal() round trip, and starts with an empty search on page 1 each time.
    import Reicon from '@/components/ui/Reicon.svelte';
    import { portal } from '@/lib/portal';
    import { sanitizeHTML } from '@/lib/sanitize';
    import { toast } from '@/lib/toast';
    import { type ChangelogEntry, type WhatsNewData, fetchLatest, loadWhatsNew, markAllAsRead, markAsRead, unreadCount } from './whatsNew.svelte';

    let { open = $bindable(false) }: { open?: boolean } = $props();

    const perPage = 1;

    let data = $state<WhatsNewData | null>(null);
    let allEntries = $state<ChangelogEntry[]>([]);
    let search = $state('');
    let page = $state(1);
    let fetching = $state(false);
    let request = 0;

    $effect(() => {
        if (open) {
            const current = ++request;
            loadWhatsNew().then((loaded) => {
                if (current !== request || !open) {
                    return;
                }
                if (!loaded) {
                    open = false;
                    return;
                }
                allEntries = loaded.entries;
                search = '';
                page = 1;
                data = loaded;
            });
        } else {
            request++;
            data = null;
        }
    });

    const filteredEntries = $derived.by(() => {
        let entries = [...allEntries];
        if (search && search.trim() !== '') {
            const searchLower = search.trim().toLowerCase();
            entries = entries.filter(
                (entry) =>
                    entry.title?.toLowerCase().includes(searchLower) ||
                    entry.content?.toLowerCase().includes(searchLower) ||
                    entry.tag_name?.toLowerCase().includes(searchLower),
            );
        }

        // Unread first, then by published date (newest first).
        return entries.sort((a, b) => {
            if (a.is_read !== b.is_read) {
                return a.is_read ? 1 : -1;
            }
            return new Date(b.published_at).getTime() - new Date(a.published_at).getTime();
        });
    });
    const paginatedEntries = $derived(filteredEntries.slice((page - 1) * perPage, (page - 1) * perPage + perPage));
    const lastPage = $derived(Math.max(1, Math.ceil(filteredEntries.length / perPage)));
    const firstVisibleEntry = $derived(filteredEntries.length === 0 ? 0 : (page - 1) * perPage + 1);
    const lastVisibleEntry = $derived(Math.min(page * perPage, filteredEntries.length));

    function goToPage(target: number): void {
        page = Math.min(Math.max(target, 1), lastPage);
    }

    function close(): void {
        open = false;
    }

    function markEntryAsRead(tagName: string): void {
        const entry = allEntries.find((e) => e.tag_name === tagName);
        if (entry) {
            entry.is_read = true;
        }
        void markAsRead(tagName);
    }

    function markAllEntriesAsRead(): void {
        allEntries.forEach((entry) => (entry.is_read = true));
        void markAllAsRead();
    }

    async function fetchLatestChangelog(): Promise<void> {
        fetching = true;
        const result = await fetchLatest();
        fetching = false;
        if (result) {
            toast(result.type, result.title, result.description);
        }
    }

    const formatDate = (value: string): string =>
        new Date(value).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' });
</script>

<svelte:window onkeydown={(event) => open && event.key === 'Escape' && close()} />

{#if open && data}
    <div use:portal class="fixed inset-0 z-[99] flex items-center justify-center p-3 sm:p-6">
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div class="absolute inset-0 bg-black/55 backdrop-blur-[2px]" onclick={close}></div>

        <section
            class="application-settings-form application-settings-section relative flex max-h-[calc(100dvh-3rem)] !w-full max-w-5xl flex-col overflow-hidden"
            style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">
            <header class="relative !pr-11">
                <div class="flex min-w-0 items-center gap-3">
                    <div class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.05] dark:text-fg-dim">
                        <svg class="size-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8"
                                d="M9.813 15.904 9 18.75l-.813-2.846a4.5 4.5 0 0 0-3.091-3.091L2.25 12l2.846-.813a4.5 4.5 0 0 0 3.091-3.091L9 5.25l.813 2.846a4.5 4.5 0 0 0 3.091 3.091L15.75 12l-2.846.813a4.5 4.5 0 0 0-3.091 3.091ZM18.259 8.715 18 9.75l-.259-1.035a3.375 3.375 0 0 0-2.456-2.456L14.25 6l1.035-.259a3.375 3.375 0 0 0 2.456-2.456L18 2.25l.259 1.035a3.375 3.375 0 0 0 2.456 2.456ZM16.894 20.567 16.5 21.75l-.394-1.183a2.25 2.25 0 0 0-1.423-1.423L13.5 18.75l1.183-.394a2.25 2.25 0 0 0 1.423-1.423l.394-1.183.394 1.183a2.25 2.25 0 0 0 1.423 1.423l1.183.394-1.183.394a2.25 2.25 0 0 0-1.423 1.423Z" />
                        </svg>
                    </div>
                    <div class="min-w-0">
                        <div class="flex flex-wrap items-center gap-2">
                            <h3>What's new</h3>
                            <span class="rounded-md bg-neutral-100 px-1.5 py-0.5 text-[11px] font-medium text-neutral-500 dark:bg-white/[0.05] dark:text-fg-faint">
                                {data.currentVersion}
                            </span>
                        </div>
                        <p class="mt-0.5 text-xs font-normal text-neutral-500 dark:text-fg-faint">
                            Product updates, fixes, and improvements.
                        </p>
                    </div>
                </div>
                <div class="flex items-center gap-2">
                    {#if data.canFetch}
                        <button disabled={fetching} class={['button gap-1.5', fetching && 'is-loading']} type="button" onclick={fetchLatestChangelog}>
                            {#if fetching}
                                <span class="inline-flex shrink-0 items-center gap-1.5">
                                    <svg class="size-3.5 shrink-0 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                        <circle class="opacity-25" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="3" />
                                        <path class="opacity-75" d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="3" stroke-linecap="round" />
                                    </svg>
                                </span>
                            {/if}
                            <svg class="size-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8"
                                    d="M20 11a8.1 8.1 0 0 0-15.5-2M4 4v5h5m-5 4a8.1 8.1 0 0 0 15.5 2m.5 5v-5h-5" />
                            </svg>
                            Fetch Latest
                        </button>
                    {/if}
                    {#if unreadCount() > 0}
                        <button class="button" type="button" onclick={markAllEntriesAsRead}>
                            Mark all read
                        </button>
                    {/if}
                </div>
                <button onclick={close}
                    class="absolute right-2 top-2 flex size-7 cursor-pointer items-center justify-center rounded-md text-neutral-500 outline-0 hover:bg-neutral-100 hover:text-black focus-visible:ring-1 focus-visible:ring-accent dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                    aria-label="Close What's new">
                    <Reicon name="x" class="size-4" />
                </button>
            </header>

            <div class="application-settings-section-body flex min-h-0 flex-1 flex-col !p-0">
                <div class="flex shrink-0 items-center gap-3 border-b border-neutral-200 p-3 dark:border-white/[0.06]">
                    <div class="relative w-full max-w-sm">
                        <Reicon name="search" class="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-neutral-400" />
                        <input bind:value={search} oninput={() => (page = 1)} type="search" placeholder="Search updates" class="input !pl-9" />
                    </div>
                    <span class="ml-auto hidden text-xs text-neutral-500 sm:block dark:text-fg-faint">{`${filteredEntries.length} ${filteredEntries.length === 1 ? 'update' : 'updates'}`}</span>
                </div>

                <div class="min-h-0 flex-1 overflow-y-auto p-4 scrollbar sm:p-5">
                    {#if filteredEntries.length > 0}
                        <div>
                            {#each paginatedEntries as entry (entry.tag_name)}
                                <article>
                                    <div class="mb-4 flex items-start gap-4">
                                        <div class="min-w-0 flex-1">
                                            <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
                                                {#if entry.title}
                                                    <a href="https://github.com/coollabsio/coolify/releases/tag/{entry.tag_name}"
                                                        target="_blank" rel="noopener noreferrer"
                                                        class="inline-flex min-w-0 items-center gap-1.5 text-sm font-semibold text-black hover:text-accent dark:text-fg">
                                                        <span class="truncate">{entry.title}</span>
                                                        <svg class="inline-flex w-3 h-3 dark:text-neutral-400 text-black" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                                                                d="M10 6H6a2 2 0 00-2 2v10a2 2 0 002 2h10a2 2 0 002-2v-4M14 4h6m0 0v6m0-6L10 14" />
                                                        </svg>
                                                    </a>
                                                {/if}
                                                {#if entry.tag_name === data.currentVersion}
                                                    <span class="rounded-md bg-success/10 px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-success">
                                                        Current
                                                    </span>
                                                {/if}
                                                <span class="text-xs text-neutral-500 dark:text-fg-faint">{formatDate(entry.published_at)}</span>
                                            </div>
                                        </div>
                                        {#if !entry.is_read}
                                            <button onclick={() => markEntryAsRead(entry.tag_name)}
                                                class="shrink-0 cursor-pointer rounded-md px-2 py-1 text-xs font-medium text-neutral-500 hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                                                title="Mark as read">
                                                Mark read
                                            </button>
                                        {/if}
                                    </div>
                                    <!-- The changelog of the instance (ChangelogService renders its Markdown); the Livewire modal uses x-html. Sanitized as defense in depth. -->
                                    <div class="max-w-none text-sm leading-6 text-neutral-600 dark:text-fg-dim [&_a]:font-medium [&_a]:text-accent [&_code]:rounded [&_code]:bg-neutral-100 [&_code]:px-1 [&_code]:py-0.5 dark:[&_code]:bg-white/[0.06] [&_h2]:mb-2 [&_h2]:mt-5 [&_h2]:text-base [&_h2]:font-semibold [&_h2]:text-black dark:[&_h2]:text-fg [&_h3]:mb-2 [&_h3]:mt-4 [&_h3]:text-sm [&_h3]:font-semibold [&_h3]:text-black dark:[&_h3]:text-fg [&_li]:my-1 [&_ul]:ml-5 [&_ul]:list-disc">
                                        {@html sanitizeHTML(entry.content_html, { changelog: true })}
                                    </div>
                                </article>
                            {/each}
                        </div>
                    {:else}
                        <div class="flex min-h-64 flex-col items-center justify-center px-6 py-12 text-center">
                            <div class="mb-3 flex size-10 items-center justify-center rounded-lg bg-neutral-100 text-neutral-400 dark:bg-white/[0.05] dark:text-fg-faint">
                                <Reicon name="documentation" class="size-5" />
                            </div>
                            <h3 class="text-sm font-medium text-black dark:text-fg">No updates found</h3>
                            <p class="mt-1 max-w-sm text-sm text-neutral-500 dark:text-fg-faint">
                                {#if search.trim() !== ''}
                                    <span>No releases match your search.</span>
                                {:else}
                                    <span>There are no product updates available yet.</span>
                                {/if}
                            </p>
                        </div>
                    {/if}
                </div>
                {#if filteredEntries.length > 0}
                    <div class="flex min-h-14 shrink-0 items-center justify-between gap-3 border-t border-neutral-200 px-4 py-3 dark:border-white/[0.08]">
                        <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                            Showing
                            <span class="tabular-nums text-black dark:text-fg">{`${firstVisibleEntry}–${lastVisibleEntry}`}</span>
                            of
                            <span class="tabular-nums text-black dark:text-fg">{filteredEntries.length}</span>
                        </p>
                        <div class="inline-flex h-8 overflow-hidden rounded-lg border border-neutral-200 dark:border-white/[0.10]">
                            <button type="button"
                                class="flex w-10 items-center justify-center border-r border-neutral-200 text-neutral-500 transition-colors hover:bg-neutral-100 disabled:cursor-not-allowed disabled:opacity-35 dark:border-white/[0.10] dark:text-fg-dim dark:hover:bg-white/[0.06]"
                                aria-label="First page" title="First page" onclick={() => goToPage(1)} disabled={page === 1}>
                                <svg class="size-3.5" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                    <path d="M18 6L12 12L18 18M11 6L5 12L11 18" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
                                </svg>
                            </button>
                            <button type="button"
                                class="flex w-10 items-center justify-center border-r border-neutral-200 text-neutral-500 transition-colors hover:bg-neutral-100 disabled:cursor-not-allowed disabled:opacity-35 dark:border-white/[0.10] dark:text-fg-dim dark:hover:bg-white/[0.06]"
                                aria-label="Previous page" title="Previous page" onclick={() => goToPage(page - 1)} disabled={page === 1}>
                                <svg class="size-3.5" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                    <path d="M15 6L9 12L15 18" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
                                </svg>
                            </button>
                            <span class="flex min-w-12 items-center justify-center border-r border-neutral-200 px-3 text-[13px] tabular-nums text-black dark:border-white/[0.10] dark:text-fg">{page}</span>
                            <button type="button"
                                class="flex w-10 items-center justify-center border-r border-neutral-200 text-neutral-500 transition-colors hover:bg-neutral-100 disabled:cursor-not-allowed disabled:opacity-35 dark:border-white/[0.10] dark:text-fg-dim dark:hover:bg-white/[0.06]"
                                aria-label="Next page" title="Next page" onclick={() => goToPage(page + 1)} disabled={page === lastPage}>
                                <svg class="size-3.5" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                    <path d="M9 6L15 12L9 18" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
                                </svg>
                            </button>
                            <button type="button"
                                class="flex w-10 items-center justify-center text-neutral-500 transition-colors hover:bg-neutral-100 disabled:cursor-not-allowed disabled:opacity-35 dark:text-fg-dim dark:hover:bg-white/[0.06]"
                                aria-label="Last page" title="Last page" onclick={() => goToPage(lastPage)} disabled={page === lastPage}>
                                <svg class="size-3.5" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                    <path d="M6 6L12 12L6 18M13 6L19 12L13 18" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
                                </svg>
                            </button>
                        </div>
                    </div>
                {/if}
            </div>
        </section>
    </div>
{/if}
