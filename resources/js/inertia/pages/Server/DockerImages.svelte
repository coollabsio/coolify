<script lang="ts">
    // livewire/server/docker-images.blade.php (Livewire\Server\DockerImages). The images are read over SSH after the
    // page shows (wire:init="load") and on Refresh; search, sort, and paging run in the browser on that list.
    import { onMount } from 'svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import { requestJson } from '@/components/server/api';
    import type { ServerLayoutData } from '@/components/server/types';
    import Button from '@/components/ui/Button.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SkeletonTable from '@/components/ui/skeleton/Table.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import { toast } from '@/lib/toast';

    /** ListDockerImages::summarize(). */
    type DockerImage = {
        id: string;
        short_id: string;
        repository: string;
        tag: string;
        dangling: boolean;
        reference: string;
        size: string | null;
        size_bytes: number;
        created: string | null;
        created_at: number;
        containers: string[];
    };
    type ImageList = { images: DockerImage[]; usage: { size: string; reclaimable: string } | null };

    let { serverLayout, canUpdate, urls }: {
        serverLayout: ServerLayoutData;
        canUpdate: boolean;
        urls: { list: string; delete: string };
    } = $props();

    let images = $state<DockerImage[]>([]);
    let usage = $state<ImageList['usage']>(null);
    let loaded = $state(false);
    let loading = $state(false);
    let search = $state('');
    let sort = $state('');
    let perPage = $state(10);
    let currentPage = $state(1);
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    let searchInput = $state('');

    /** DockerImages::sortColumns(). */
    const sortColumns: Record<string, (image: DockerImage) => string | number> = {
        repository: (image) => `${image.repository}:${image.tag}`,
        tag: (image) => image.tag,
        id: (image) => image.short_id,
        created: (image) => image.created_at ?? 0,
        size: (image) => image.size_bytes ?? 0,
        used: (image) => image.containers.join(', '),
    };

    const compare = (a: string | number, b: string | number): number => (a < b ? -1 : a > b ? 1 : 0);

    const visible = $derived.by(() => {
        const term = search.trim().toLowerCase();
        let rows = term === '' ? images : images.filter((image) => `${image.repository}:${image.tag} ${image.short_id}`.toLowerCase().includes(term));
        const column = sortColumns[sort.slice(0, sort.lastIndexOf('_'))];
        if (column) {
            const direction = sort.endsWith('_desc') ? -1 : 1;
            rows = [...rows].sort((a, b) => direction * (compare(column(a), column(b)) || compare(a.reference, b.reference)));
        }
        return rows;
    });
    const total = $derived(visible.length);
    const lastPage = $derived(Math.max(1, Math.ceil(total / perPage)));
    const pageNumber = $derived(Math.max(1, Math.min(currentPage, lastPage)));
    const pageRows = $derived(visible.slice((pageNumber - 1) * perPage, pageNumber * perPage));
    const from = $derived(total === 0 ? 0 : (pageNumber - 1) * perPage + 1);
    const to = $derived(Math.min(total, pageNumber * perPage));

    async function load(): Promise<void> {
        loading = true;
        const body = await requestJson<ImageList>(urls.list, { method: 'POST' });
        if (body) {
            images = body.images;
            usage = body.usage;
        }
        loading = false;
        loaded = true;
    }

    onMount(() => {
        load();
    });

    function onSearchInput(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => {
            search = searchInput;
            currentPage = 1;
        }, 300);
    }

    async function deleteImage(reference: string): Promise<true> {
        const body = await requestJson<ImageList & { toast: { type: 'success'; title: string; description: string } }>(urls.delete, {
            method: 'POST',
            data: { reference },
        });
        if (body) {
            toast(body.toast.type, body.toast.title, body.toast.description);
            if (body.images) {
                images = body.images;
                usage = body.usage;
            } else {
                await load();
            }
        }
        return true;
    }
</script>

<ServerLayout {serverLayout} activeMenu="docker-images">
    <div class="application-settings-form w-full min-w-0">
        <SettingsSection id="server-docker-images-section" title="Images"
            helper="Docker images stored on this server. Images that no container uses can be deleted here." flush>
            {#snippet badges()}
                {#if usage}
                    <StatusBadge status={`Total ${usage.size}`} type="neutral" />
                    <StatusBadge status={`Reclaimable ${usage.reclaimable}`} type="warning" />
                {/if}
            {/snippet}
            {#snippet actions()}
                <Button onclick={load} {loading}>
                    <Reicon name="refresh" class="size-3.5" />
                    Refresh
                </Button>
            {/snippet}

            <div class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                <div class="relative w-full max-w-sm">
                    <Reicon name="search"
                        class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input bind:value={searchInput} oninput={onSearchInput} type="search"
                        placeholder="Search images by repository, tag or ID" aria-label="Search images"
                        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                </div>
            </div>

            {#if !loaded}
                <div role="status">
                    <span class="sr-only">Reading images from the Docker daemon</span>
                    <SkeletonTable flush rows={6} />
                </div>
            {:else if total === 0}
                <div class="p-6">
                    <Empty size="sm" title={search.trim() !== '' ? 'No matching images' : 'No images found'}
                        description={search.trim() !== '' ? 'Try another repository, tag or ID, or clear the search.' : 'Images pulled or built on this server will appear here.'}
                        iconName="layers" />
                </div>
            {:else}
                <div class="data-table transition-opacity">
                    <div class="data-table-header server-images-table-grid">
                        <SortHeader label="Repository" asc="repository_asc" desc="repository_desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                        <SortHeader label="Tag" asc="tag_asc" desc="tag_desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                        <SortHeader label="Image ID" asc="id_asc" desc="id_desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                        <SortHeader label="Created" asc="created_asc" desc="created_desc" first="desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                        <SortHeader label="Size" asc="size_asc" desc="size_desc" first="desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                        <SortHeader label="Used by" asc="used_asc" desc="used_desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                        <span class="text-right">Actions</span>
                    </div>
                    {#each pageRows as image (image.reference)}
                        <div class="data-table-row server-images-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                            <div class="min-w-0 truncate text-[12px] font-medium text-neutral-950 dark:text-fg" title={image.repository}>
                                {image.repository}
                            </div>
                            <div class="min-w-0 truncate text-[11px] text-neutral-600 dark:text-fg-dim">
                                {image.tag}
                            </div>
                            <div class="flex min-w-0 items-center gap-1">
                                <span class="truncate font-mono text-[11px] text-neutral-600 dark:text-fg-dim">
                                    {image.short_id}
                                </span>
                                <CopyButton value={image.id} label="Copy image ID" />
                            </div>
                            <div class="truncate text-[11px] text-neutral-600 dark:text-fg-dim">
                                {image.created}
                            </div>
                            <div class="text-[11px] text-neutral-600 dark:text-fg-dim">{image.size}</div>
                            <div class="min-w-0">
                                {#if image.containers.length === 0}
                                    <StatusBadge status="Unused" type="warning" />
                                {:else}
                                    <span class="block truncate text-[11px] text-neutral-600 dark:text-fg-dim" title={image.containers.join(', ')}>
                                        {image.containers.join(', ')}
                                    </span>
                                {/if}
                            </div>
                            <div class="flex justify-end">
                                {#if image.containers.length === 0 && canUpdate}
                                    <ModalConfirmation title="Delete Docker Image?"
                                        actions={[`Delete ${image.reference} from this server.`, 'It has to be pulled or built again before it can be used.']}
                                        confirmationText={image.reference} confirmationLabel="Confirm by entering the image reference"
                                        shortConfirmationLabel="Image" step2ButtonText="Delete Image" isErrorButton confirmWithPassword={false}
                                        onsubmit={() => deleteImage(image.reference)}>
                                        {#snippet trigger()}
                                            <button type="button"
                                                class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                                title="Delete image" aria-label="Delete {image.reference}">
                                                <Reicon name="trash" class="size-3.5" />
                                            </button>
                                        {/snippet}
                                    </ModalConfirmation>
                                {/if}
                            </div>
                        </div>
                    {/each}
                </div>
                <TablePagination {from} {to} {total} currentPage={pageNumber} {lastPage}
                    onprevious={() => (currentPage = pageNumber - 1)} onnext={() => (currentPage = pageNumber + 1)}>
                    {#snippet pageSize()}
                        <PageSizeSelect storageKey="coolify.page-size.server-docker-images" selected={perPage}
                            onapply={(size) => { perPage = Math.max(1, Math.min(100, size)); currentPage = 1; }} />
                    {/snippet}
                </TablePagination>
            {/if}
        </SettingsSection>
    </div>
</ServerLayout>
