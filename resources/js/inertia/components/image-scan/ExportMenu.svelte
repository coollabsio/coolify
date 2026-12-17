<script lang="ts">
    // components/image-scan/export-menu.blade.php: the Export menu of a vulnerability list. The rows are those that
    // the list shows on all its pages, so the server builds the text and the files from the current filters.
    // Props:
    //   count      the number of rows in the list (all pages); 0 disables the menu.
    //   noun       the row noun for the texts ("finding", "resource").
    //   withIds    shows "Copy IDs".
    //   exportUrl  GET endpoint; `?format=markdown|ids` answers JSON {text}, `?format=csv|json` downloads a file.
    //              `query` is added to it (the filters of the list).
    //   query      the filter state of the list, as query parameters.
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';
    import { toast } from '@/lib/toast';

    let { count, noun = 'finding', withIds = true, exportUrl, query = {} }: {
        count: number;
        noun?: string;
        withIds?: boolean;
        exportUrl: string;
        query?: Record<string, string | number | boolean | string[] | null | undefined>;
    } = $props();

    const countText = $derived(`${count.toLocaleString('en-US')} ${count === 1 ? noun : `${noun}s`}`);

    function url(format: string): string {
        const params = new URLSearchParams();
        for (const [key, value] of Object.entries(query)) {
            if (Array.isArray(value)) {
                value.forEach((item) => params.append(`${key}[]`, item));
            } else if (value !== null && value !== undefined && value !== '') {
                params.set(key, typeof value === 'boolean' ? (value ? '1' : '0') : String(value));
            }
        }
        params.set('format', format);

        return `${exportUrl}${exportUrl.includes('?') ? '&' : '?'}${params.toString()}`;
    }

    // window.copyTextToClipboard of the Blade menu: the clipboard write starts in the click, with the text later.
    async function copy(close: () => void, format: 'markdown' | 'ids', done: string): Promise<void> {
        close();
        if (!navigator.clipboard) {
            toast('error', 'Error', 'The clipboard needs HTTPS or localhost.');
            return;
        }
        const text = fetch(url(format), { headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' }, credentials: 'same-origin' })
            .then((response) => (response.ok ? response.json() : Promise.reject(new Error(String(response.status)))))
            .then((body: { text: string }) => body.text);
        try {
            if (typeof ClipboardItem !== 'undefined' && navigator.clipboard.write) {
                await navigator.clipboard.write([new ClipboardItem({ 'text/plain': text.then((value) => new Blob([value], { type: 'text/plain' })) })]);
            } else {
                await navigator.clipboard.writeText(await text);
            }
            toast('success', 'Success', done);
        } catch {
            toast('error', 'Error', 'Could not copy the list.');
        }
    }

    function download(close: () => void, format: 'csv' | 'json'): void {
        close();
        window.location.href = keepSvelteUi(url(format));
    }
</script>

<TableDropdown role="menu" panelClass="w-64! p-1!">
    {#snippet trigger(open)}
        <button type="button" class="button normal-case!" aria-haspopup="menu" aria-expanded={open} disabled={count === 0}>
            <Reicon name="download" class="size-3.5" />
            Export
            <Reicon name="chevron-down" class="size-3.5" />
        </button>
    {/snippet}
    {#snippet children(close)}
        <p class="px-2 pb-1.5 pt-1 text-[11px] leading-4 text-neutral-500 dark:text-fg-faint">
            The {countText} in this list, from all pages.
        </p>
        <button type="button" class="listbox-option" role="menuitem" onclick={() => copy(close, 'markdown', `Copied ${countText} as Markdown.`)}>
            <span class="flex-1 text-left">Copy as Markdown table</span>
        </button>
        {#if withIds}
            <button type="button" class="listbox-option" role="menuitem" onclick={() => copy(close, 'ids', `Copied the IDs of ${countText}.`)}>
                <span class="flex-1 text-left">Copy IDs</span>
            </button>
        {/if}
        <div class="my-1 border-t border-neutral-200 dark:border-white/[0.08]" role="separator"></div>
        <button type="button" class="listbox-option" role="menuitem" onclick={() => download(close, 'csv')}>
            <span class="flex-1 text-left">Download CSV</span>
        </button>
        <button type="button" class="listbox-option" role="menuitem" onclick={() => download(close, 'json')}>
            <span class="flex-1 text-left">Download JSON</span>
        </button>
    {/snippet}
</TableDropdown>
