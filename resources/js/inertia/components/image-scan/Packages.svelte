<script lang="ts">
    // The "Packages and SBOM" section of a resource: livewire:image-scan.packages (Livewire\ImageScan\Packages with
    // livewire/image-scan/packages.blade.php). The packages of the images the resource runs, with search, type and
    // image filters, pages, and the SBOM downloads. Renders nothing before the first scan with a package list.
    //
    // Props:
    //   resourceType  'application' | 'database' | 'service'
    //   resourceUuid  the uuid of the resource
    //
    // The component loads its state from GET /image-scan/{type}/{uuid}/packages (Web\ImageScan\
    // ResourceVulnerabilitiesController::packages, which authorizes `view` like the Livewire component) and loads it
    // again on the ImageScanUpdated team event of the resource.
    import { page } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import { listenTeamEvent } from '@/components/server/api';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';
    import TableFilter from '@/components/ui/table/Filter.svelte';
    import TableLoading from '@/components/ui/table/Loading.svelte';
    import TableSearch from '@/components/ui/table/Search.svelte';
    import TableToolbar from '@/components/ui/table/Toolbar.svelte';
    import ImageSelect from './ImageSelect.svelte';
    import { imageScanUrl, toQuery, type PackagesData } from './types';

    let { resourceType, resourceUuid }: { resourceType: 'application' | 'database' | 'service'; resourceUuid: string } = $props();

    let data = $state<PackagesData | null>(null);
    let searchText = $state('');
    let types = $state<string[]>([]);
    let images = $state<string[]>([]);
    let perPage = $state(10);
    let currentPage = $state(1);
    let loading = $state(false);
    let requestId = 0;
    let searchTimer: ReturnType<typeof setTimeout> | undefined;

    const url = $derived(imageScanUrl(resourceType, resourceUuid, 'packages'));

    async function load(): Promise<void> {
        const id = ++requestId;
        loading = true;
        try {
            const response = await fetch(`${url}?${toQuery({ search: searchText, types, images, perPage, page: currentPage })}`, {
                headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' },
                credentials: 'same-origin',
            });
            if (id !== requestId || !response.ok) {
                return;
            }
            const body = (await response.json()) as PackagesData;
            if (id === requestId) {
                data = body;
                images = body.images;
                currentPage = body.pagination.currentPage;
            }
        } catch {
            // The next event loads again.
        } finally {
            if (id === requestId) {
                loading = false;
            }
        }
    }

    $effect(() => {
        void url;
        untrack(() => load());
    });

    $effect(() => {
        const teamId = (page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id;

        return listenTeamEvent(teamId, 'ImageScanUpdated', (payload) => {
            if (data?.eventUuids.includes(String(payload.resourceUuid ?? ''))) {
                load();
            }
        });
    });

    function reload(firstPage = true): void {
        if (firstPage) {
            currentPage = 1;
        }
        load();
    }

    function onSearch(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => reload(), 300);
    }

    function toggleType(type: string): void {
        types = types.includes(type) ? types.filter((item) => item !== type) : [...types, type];
        reload();
    }

    const checkbox = (selected: boolean): string => selected
        ? 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white'
        : 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]';
    const groupLabel = 'px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint';
</script>

<div class="contents">
    {#if data?.hasScans}
        <SettingsSection id="packages-section" title="Packages and SBOM" collapsible flush
            helper="The software packages that Coolify found in the image, with their versions and licenses. The SBOM (software bill of materials) is the full list of these packages in a standard format (CycloneDX or SPDX). Download it for audits or for other security tools.">
            {#snippet actions()}
                <TableDropdown role="menu" panelClass="min-w-56! p-1!">
                    {#snippet trigger(open)}
                        <button type="button" class="button normal-case!" aria-haspopup="menu" aria-expanded={open}>
                            <Reicon name="download" class="size-3.5" />
                            Download SBOM
                            <Reicon name="chevron-down" class="size-3.5" />
                        </button>
                    {/snippet}
                    {#snippet children(close)}
                        {#each data?.downloads ?? [] as download (download.image + download.cyclonedx)}
                            {#if (data?.downloads.length ?? 0) > 1}
                                <span class="{groupLabel} block max-w-72 truncate normal-case tracking-normal" title={download.image}>{download.image}</span>
                            {/if}
                            <a class="listbox-option" role="menuitem" href={download.cyclonedx} download onclick={close}>CycloneDX 1.6 JSON</a>
                            <a class="listbox-option" role="menuitem" href={download.spdx} download onclick={close}>SPDX 2.3 JSON</a>
                        {/each}
                    {/snippet}
                </TableDropdown>
            {/snippet}

            <TableToolbar class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                {#snippet search()}
                    <TableSearch placeholder="Search packages" bind:value={searchText} oninput={onSearch} {loading} />
                {/snippet}
                <ImageSelect options={data.imageOptions} selected={images} onselect={(image) => { images = image === '' ? [] : [image]; reload(); }} />
                {#if data.typeOptions.length > 0}
                    <TableFilter activeCount={types.length} onreset={() => { types = []; reload(); }}>
                        {#snippet children()}
                            <span class={groupLabel}>Type</span>
                            {#each data?.typeOptions ?? [] as option (option)}
                                {@const selected = types.includes(option)}
                                <button type="button" class="listbox-option" role="option" aria-selected={selected ? 'true' : 'false'} onclick={() => toggleType(option)}>
                                    <span class="truncate">{option}</span>
                                    <span class={checkbox(selected)}>
                                        {#if selected}
                                            <svg class="size-3" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                                <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
                                            </svg>
                                        {/if}
                                    </span>
                                </button>
                            {/each}
                        {/snippet}
                    </TableFilter>
                {/if}
            </TableToolbar>

            {#if data.truncated}
                <div class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                    <Callout type="info" title="Too many packages">Only the first 10,000 are shown.</Callout>
                </div>
            {/if}

            <div class="relative">
                <TableLoading {loading} />
                {#if data.items.length === 0}
                    <Empty size="sm" title={data.total === 0 ? 'No packages found.' : 'No matching packages'}
                        description={data.total === 0 ? null : 'Try another search, or reset the filters.'} />
                {:else}
                    <div class="data-table">
                        <div class={['data-table-header image-scan-sbom-grid', data.showsImage && 'has-image']}>
                            <span>Package</span>
                            <span>Version</span>
                            <span class="image-scan-secondary">Type</span>
                            {#if data.showsImage}
                                <span class="image-scan-secondary">Image</span>
                            {/if}
                            <span class="image-scan-secondary">License</span>
                        </div>
                        {#each data.items as item (item.key)}
                            <div class={['data-table-row image-scan-sbom-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]', data.showsImage && 'has-image']}>
                                <span class="min-w-0 truncate text-[12px] font-medium text-neutral-950 dark:text-fg" title={item.purl || item.name}>{item.name}</span>
                                <span class="min-w-0 truncate font-mono text-[11px] text-neutral-600 dark:text-fg-dim">{item.version}</span>
                                <span class="image-scan-secondary min-w-0 truncate text-[11px] text-neutral-600 dark:text-fg-dim">{item.type}</span>
                                {#if data.showsImage}
                                    <span class="image-scan-secondary min-w-0 truncate text-[11px] text-neutral-500 dark:text-fg-faint" title={item.image}>{item.image}</span>
                                {/if}
                                <span class="image-scan-secondary min-w-0 truncate text-[11px] text-neutral-600 dark:text-fg-dim" title={item.licenses.join(', ')}>{item.licenses.join(', ')}</span>
                            </div>
                        {/each}
                    </div>
                {/if}
            </div>

            <TablePagination {...data.pagination} {loading} onprevious={() => { currentPage -= 1; reload(false); }} onnext={() => { currentPage += 1; reload(false); }}>
                {#snippet pageSize()}
                    <PageSizeSelect selected={perPage} storageKey="coolify.page-size.image-scan-packages" onapply={(size) => { perPage = size; reload(); }} />
                {/snippet}
            </TablePagination>
        </SettingsSection>
    {/if}
</div>
