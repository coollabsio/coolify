<script lang="ts">
    // components/page-size-select.blade.php (Alpine variant): a page size menu with a "Custom…" number input.
    // The size is saved in localStorage under storageKey and read back when the component starts.
    import { onMount, tick } from 'svelte';
    import { iconHref } from '@/lib/shell.svelte';
    import { toast } from '@/lib/toast';
    import Reicon from '@/components/ui/Reicon.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';

    let {
        options = [10, 25, 50, 100],
        selected = null,
        storageKey = null,
        onapply,
    }: {
        options?: number[];
        selected?: number | null;
        storageKey?: string | null;
        /** Sets the page size (and the page back to 1) of the list. */
        onapply: (pageSize: number) => void;
    } = $props();

    // svelte-ignore state_referenced_locally (the initial size, as in the x-data of the Blade component)
    let selectedPageSize = $state(selected ?? options[0]);
    // svelte-ignore state_referenced_locally
    let customPageSize = $state<number | string | null>(selected ?? options[0]);
    let customizingPageSize = $state(false);
    let customInput = $state<HTMLInputElement>();

    function applyPageSize(value: number | string | null): void {
        if (value === '' || value === null) {
            customizingPageSize = false;
            return;
        }
        if (Number(value) > 100) {
            toast('warning', 'Maximum is 100 rows per page.');
        }
        const pageSizeValue = Math.min(100, Math.max(1, Number(value) || 1));
        selectedPageSize = pageSizeValue;
        customPageSize = pageSizeValue;
        customizingPageSize = false;
        onapply(pageSizeValue);
        if (storageKey) {
            localStorage.setItem(storageKey, String(pageSizeValue));
        }
    }

    onMount(() => {
        if (storageKey) {
            const savedPageSize = Number(localStorage.getItem(storageKey));
            if (savedPageSize >= 1 && savedPageSize <= 100) {
                applyPageSize(savedPageSize);
            }
        }
    });

    async function customize(close: () => void): Promise<void> {
        close();
        customPageSize = '';
        customizingPageSize = true;
        await tick();
        customInput?.focus();
    }
</script>

<div class="mb-0! flex h-7 items-center gap-1.5 text-[11px] text-neutral-500 dark:text-fg-dim">
    <div style:display={customizingPageSize ? 'none' : null}>
        <TableDropdown panelClass="min-w-24!">
            {#snippet trigger(open)}
                <button type="button" aria-label="Items per page" aria-haspopup="listbox" aria-expanded={open}
                    class="flex h-7! items-center gap-1 whitespace-nowrap rounded-md border border-neutral-200 pr-1.5 pl-2 text-[11px]! leading-none! tabular-nums text-neutral-500 transition-colors hover:bg-neutral-100 hover:text-black disabled:pointer-events-none disabled:opacity-35 dark:border-white/[0.08] dark:text-fg-dim dark:hover:bg-white/[0.06] dark:hover:text-fg">
                    <span>{selectedPageSize}</span>
                    <span class="text-neutral-400 dark:text-fg-faint">/ page</span>
                    <Reicon name="chevron-down" class="size-3.5 shrink-0 text-neutral-400 dark:text-fg-faint" />
                </button>
            {/snippet}
            {#snippet children(close)}
                {#each options as option (option)}
                    <button type="button" class="listbox-option" role="option" aria-selected={selectedPageSize === option}
                        onclick={() => { close(); applyPageSize(option); }}>
                        <span>{option}</span>
                        <!-- components/reicon.blade.php with x-show -->
                        <svg class="size-4 size-3.5" viewBox="0 0 24 24" fill="none" xmlns="http://www.w3.org/2000/svg"
                            aria-hidden="true" style:display={selectedPageSize === option ? null : 'none'}>
                            <use href={iconHref('check')}></use>
                        </svg>
                    </button>
                {/each}
                <button type="button" class="listbox-option" role="option" aria-selected={!options.includes(selectedPageSize)}
                    onclick={() => customize(close)}>
                    Custom…
                </button>
            {/snippet}
        </TableDropdown>
    </div>
    <input bind:this={customInput} bind:value={customPageSize} style:display={customizingPageSize ? null : 'none'}
        onkeydown={(event) => {
            if (event.key === 'Enter') { event.preventDefault(); applyPageSize(customPageSize); }
            if (event.key === 'Escape') { event.preventDefault(); customizingPageSize = false; }
        }}
        onblur={() => customizingPageSize && applyPageSize(customPageSize)}
        type="number" min="1" max="100" placeholder="1–100" inputmode="numeric" aria-label="Custom items per page"
        class="mb-0! h-7! w-14! rounded-md! border-neutral-200! bg-transparent! px-1.5! py-0! text-[11px]! tabular-nums shadow-none! focus:border-neutral-300! focus:ring-0! dark:border-white/[0.08]! dark:text-fg-dim!" />
</div>
