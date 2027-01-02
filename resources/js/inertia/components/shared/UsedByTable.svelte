<script lang="ts">
    // The searchable table of the resources that use a destination or a Git source.
    import AppLink from '@/components/ui/AppLink.svelte';
    import SearchRow from '@/components/ui/table/SearchRow.svelte';

    let { rows, detailLabel, truncateDetail = false }: {
        /** `searchText` is in lower case. Without a `url` the row is not a link. */
        rows: { project: string | null; environment: string | null; name: string; detail: string; url: string | null; searchText: string }[];
        /** The heading of the last column. */
        detailLabel: string;
        truncateDetail?: boolean;
    } = $props();
    type Row = (typeof rows)[number];

    let search = $state('');
    const visible = (row: Row): boolean => search === '' || row.searchText.includes(search.toLowerCase());
    const columns = 'grid min-w-[680px] grid-cols-[minmax(10rem,.8fr)_minmax(10rem,.8fr)_minmax(12rem,1fr)_8rem] border-b border-neutral-200 px-4 py-2.5';
    const rowClass = `${columns} min-h-13 items-center text-[12px] last:border-b-0 dark:border-white/[0.07]`;
</script>

{#snippet cells(row: Row)}
    <span class="truncate text-neutral-500 dark:text-fg-dim">{row.project ?? ''}</span>
    <span class="truncate text-neutral-500 dark:text-fg-dim">{row.environment ?? ''}</span>
    <span class="truncate font-medium text-black dark:text-fg">{row.name}</span>
    <span class={[truncateDetail && 'truncate', 'text-neutral-500 dark:text-fg-dim']}>{row.detail}</span>
{/snippet}

<SearchRow placeholder="Search resources" bind:search />
<div class="overflow-x-auto">
    <div class="{columns} bg-neutral-50 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
        <div>Project</div>
        <div>Environment</div>
        <div>Resource</div>
        <div>{detailLabel}</div>
    </div>
    {#each rows as row, index (index)}
        {#if row.url !== null}
            <AppLink href={row.url} style={visible(row) ? undefined : 'display: none;'}
                class="{rowClass} transition-colors hover:bg-neutral-50 hover:no-underline dark:hover:bg-white/[0.025]">
                {@render cells(row)}
            </AppLink>
        {:else}
            <div class={rowClass} style:display={visible(row) ? null : 'none'}>
                {@render cells(row)}
            </div>
        {/if}
    {/each}
</div>
