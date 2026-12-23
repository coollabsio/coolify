<script lang="ts">
    // components/client-pagination.blade.php: the pager under a list that pages in the browser. It is hidden
    // while the list fits on the smallest page size.
    import Reicon from '@/components/ui/Reicon.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';

    let {
        summary,
        total,
        page = $bindable(),
        totalPages,
        storageKey,
        options = [10, 25, 50, 100],
        show = true,
        class: className = '',
        onpagesize,
    }: {
        summary: string;
        total: number;
        page: number;
        totalPages: number;
        storageKey: string;
        options?: number[];
        /** The x-show that the caller adds to the footer. */
        show?: boolean;
        class?: string;
        onpagesize: (pageSize: number) => void;
    } = $props();
</script>

<footer hidden={Number(total) <= Math.min(...options)} style:display={show ? null : 'none'}
    class="pager flex min-h-11 items-center justify-between border-t border-neutral-200 px-4 text-[11px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint {className}">
    <div class="flex items-center gap-3">
        <span class="inline-flex h-7 items-center whitespace-nowrap tabular-nums">{summary}</span>
        <PageSizeSelect {options} {storageKey} onapply={onpagesize} />
    </div>
    <div class="flex items-center gap-1">
        <button type="button" onclick={() => (page = Math.max(1, page - 1))} disabled={page === 1}
            class="flex size-7 items-center justify-center rounded-md border border-neutral-200 text-neutral-500 transition-colors hover:bg-neutral-100 hover:text-black disabled:pointer-events-none disabled:opacity-35 dark:border-white/[0.08] dark:text-fg-dim dark:hover:bg-white/[0.06] dark:hover:text-fg"
            aria-label="Previous page">
            <Reicon name="arrow-right" class="size-3.5 rotate-180" />
        </button>
        <button type="button" onclick={() => (page = Math.min(totalPages, page + 1))} disabled={page >= totalPages}
            class="flex size-7 items-center justify-center rounded-md border border-neutral-200 text-neutral-500 transition-colors hover:bg-neutral-100 hover:text-black disabled:pointer-events-none disabled:opacity-35 dark:border-white/[0.08] dark:text-fg-dim dark:hover:bg-white/[0.06] dark:hover:text-fg"
            aria-label="Next page">
            <Reicon name="arrow-right" class="size-3.5" />
        </button>
    </div>
</footer>
