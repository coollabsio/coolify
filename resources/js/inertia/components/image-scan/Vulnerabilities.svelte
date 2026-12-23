<script lang="ts">
    // The Security section of a resource: livewire:image-scan.vulnerabilities (Livewire\ImageScan\Vulnerabilities with
    // livewire/image-scan/vulnerabilities.blade.php and its partials). The main card (status, the one action, the images,
    // the scan progress and errors) and the "All findings" list with its filters, views, pages, exports, and ignores.
    //
    // Props:
    //   resourceType  'application' | 'database' | 'service'
    //   resourceUuid  the uuid of the resource
    //
    // The component loads its state from GET /image-scan/{type}/{uuid}/vulnerabilities (Web\ImageScan\
    // ResourceVulnerabilitiesController, which authorizes like the Livewire component), with the list state in the
    // query, and loads it again after each action and on the ImageScanUpdated team event of the resource. A page needs
    // nothing else; it renders the component where the Blade page renders <livewire:image-scan.vulnerabilities>.
    import { page } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import { listenTeamEvent, showToasts, type ServerToast } from '@/components/server/api';
    import CheckpointItem from '@/components/server/CheckpointItem.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSectionsSkeleton from '@/components/ui/skeleton/SettingsSections.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import TableFilter from '@/components/ui/table/Filter.svelte';
    import TableLoading from '@/components/ui/table/Loading.svelte';
    import TableSearch from '@/components/ui/table/Search.svelte';
    import TableToolbar from '@/components/ui/table/Toolbar.svelte';
    import { visit } from '@/lib/shell.svelte';
    import type { ConfirmationResult } from '@/lib/confirmation';
    import { toast } from '@/lib/toast';
    import ErrorLog from './ErrorLog.svelte';
    import ExportMenu from './ExportMenu.svelte';
    import FindingRow from './FindingRow.svelte';
    import IgnoreModal from './IgnoreModal.svelte';
    import ImageSelect from './ImageSelect.svelte';
    import SecurityAction from './SecurityAction.svelte';
    import SecurityImage from './SecurityImage.svelte';
    import SeverityBadge from './SeverityBadge.svelte';
    import { imageScanUrl, toQuery, type CardButton, type FindingRow as Row, type IgnoreTarget, type IgnoreValues, type ListState, type PackageGroup, type VulnerabilitiesData } from './types';

    let { resourceType, resourceUuid }: { resourceType: 'application' | 'database' | 'service'; resourceUuid: string } = $props();

    let data = $state<VulnerabilitiesData | null>(null);
    let list = $state<ListState>({ fixState: 'fixed', showIgnored: false, severities: [], images: [], view: 'package', search: '', perPage: 10, page: 1 });
    let loading = $state(false);
    let scanning = $state(false);
    /** The open state of the image rows the user toggled (key => open); others use the row's `open`. */
    let toggledRows = $state<Record<string, boolean>>({});
    let ignoreModal = $state<IgnoreModal>();
    let requestId = 0;
    let searchTimer: ReturnType<typeof setTimeout> | undefined;

    const showUrl = $derived(imageScanUrl(resourceType, resourceUuid, 'vulnerabilities'));
    const csrf = (): string => document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '';

    async function load(): Promise<void> {
        const id = ++requestId;
        loading = true;
        try {
            const response = await fetch(`${showUrl}?${toQuery({ ...list })}`, {
                headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' },
                credentials: 'same-origin',
            });
            if (id !== requestId) {
                return;
            }
            if (!response.ok) {
                toast('error', 'Error', 'Could not load the vulnerabilities.');
                return;
            }
            const body = (await response.json()) as VulnerabilitiesData;
            if (id === requestId) {
                data = body;
                list = { ...body.state };
            }
        } catch {
            // The network is gone; the next event or action loads again.
        } finally {
            if (id === requestId) {
                loading = false;
            }
        }
    }

    /** A POST to an action endpoint; shows the toasts of the answer. */
    async function post(url: string, payload: Record<string, unknown> = {}): Promise<{ ok: boolean; status: number; body: { toasts?: ServerToast[]; message?: string; errors?: Record<string, string[]> } }> {
        const response = await fetch(url, {
            method: 'POST',
            credentials: 'same-origin',
            headers: { Accept: 'application/json', 'Content-Type': 'application/json', 'X-Requested-With': 'XMLHttpRequest', 'X-CSRF-TOKEN': csrf() },
            body: JSON.stringify(payload),
        });
        const body = await response.json().catch(() => ({}));
        if (response.ok) {
            showToasts(body.toasts);
        }

        return { ok: response.ok, status: response.status, body };
    }

    function failed(status: number, message?: string): void {
        toast('error', 'Error', status === 419 ? 'This page has expired. Reload the page and try again.' : (message ?? 'Something went wrong.'));
    }

    $effect(() => {
        void showUrl;
        untrack(() => load());
    });

    // The Livewire scanUpdated listener: a scan of the resource or one of its owners renders the section again.
    $effect(() => {
        const teamId = (page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id;

        return listenTeamEvent(teamId, 'ImageScanUpdated', (payload) => {
            if (data?.eventUuids.includes(String(payload.resourceUuid ?? ''))) {
                load();
            }
        });
    });

    function change(patch: Partial<ListState>): void {
        list = { ...list, page: 1, ...patch };
        load();
    }

    function onSearch(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => change({}), 300);
    }

    function toggleSeverity(severity: string): void {
        change({ severities: list.severities.includes(severity) ? list.severities.filter((item) => item !== severity) : [...list.severities, severity] });
    }

    function selectImage(image: string): void {
        if (image === '') {
            change({ images: [] });
        } else if (data?.imageOptions?.includes(image)) {
            change({ images: [image], showIgnored: false });
        }
    }

    /** The "n more problems" link of an image: the findings of that image, in the opened All findings section. */
    function openFindings(filter: string | null): void {
        if (filter !== null) {
            selectImage(filter);
        }
        window.dispatchEvent(new CustomEvent('open-settings-section', { detail: { id: 'all-findings-section' } }));
    }

    function setPage(next: number): void {
        list = { ...list, page: next };
        load();
    }

    async function scanNow(): Promise<void> {
        if (!data?.urls) {
            return;
        }
        scanning = true;
        try {
            const result = await post(data.urls.scan);
            if (!result.ok) {
                failed(result.status, result.body.message);
            }
            await load();
        } finally {
            scanning = false;
        }
    }

    /** The confirmed button of a card action (rebuild, updateImage, updateImages). */
    async function run(button: CardButton): Promise<ConfirmationResult> {
        if (!data?.urls) {
            return true;
        }
        const [first = '', second = ''] = button.call.args;
        const payload = {
            rebuild: {},
            updateImage: { candidateRef: first, ownerUuid: second || null },
            updateImages: { actionKey: first },
        }[button.call.method];
        const result = await post(data.urls[button.call.method], payload);
        if (!result.ok) {
            failed(result.status, result.body.message);
        }
        await load();

        return true;
    }

    async function removeOverride(service: string): Promise<void> {
        if (!data?.urls) {
            return;
        }
        const result = await post(data.urls.removeOverride, { service });
        if (!result.ok) {
            failed(result.status, result.body.message);
        }
        await load();
    }

    function openIgnore(target: IgnoreTarget): void {
        ignoreModal?.open(target);
    }

    async function ignore(values: IgnoreValues): Promise<boolean> {
        if (!data?.urls) {
            return false;
        }
        try {
            const result = await post(data.urls.ignore, {
                target: values.target,
                kind: values.kind,
                scope: values.scope,
                expires: values.expires,
                reason: values.reason,
                owner: values.owner,
            });
            if (result.status === 422) {
                // Validation errors arrive as an error toast; the modal stays open so the input can be fixed.
                toast('error', 'Error', result.body.message ?? 'The input is not valid.');
                return false;
            }
            if (!result.ok) {
                toast('error', 'Could not ignore', 'You may not have permission to do this. Reload the page and try again.');
                return false;
            }
            await load();

            return true;
        } catch {
            toast('error', 'Could not ignore', 'You may not have permission to do this. Reload the page and try again.');
            return false;
        }
    }

    const segment = 'h-7 rounded-md px-2.5 text-[12px] font-medium whitespace-nowrap transition-colors';
    const segmentActive = 'bg-white text-black shadow-sm ring-1 ring-neutral-200 dark:bg-white/[0.09] dark:text-fg dark:ring-white/[0.08]';
    const segmentIdle = 'text-neutral-500 hover:text-black dark:text-fg-faint dark:hover:text-fg';
    const checkbox = (selected: boolean): string => selected
        ? 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white'
        : 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]';
    const muted = 'text-[11px] text-neutral-500 dark:text-fg-faint';
    const format = (value: number): string => value.toLocaleString('en-US');
    const plural = (count: number, noun: string): string => `${format(count)} ${count === 1 ? noun : `${noun}s`}`;
    const capitalize = (value: string): string => value.charAt(0).toUpperCase() + value.slice(1);

    const card = $derived(data?.card ?? null);
    const isScanning = $derived(data?.progress === true);
    const checkNeeded = $derived(card?.status === 'check_needed' && !card.checking);
    const rowOpen = (key: string, initial: boolean): boolean => toggledRows[key] ?? initial;
    const groups = $derived((data?.grouped ? data.items ?? [] : []) as PackageGroup[]);
    const findingRows = $derived((data?.grouped ? [] : data?.items ?? []) as Row[]);
    const exportQuery = $derived({ fixState: list.fixState, showIgnored: list.showIgnored, severities: list.severities, images: list.images, view: list.view, search: list.search });
</script>

{#if data === null}
    <SettingsSectionsSkeleton count={2} />
{:else}
    <div class="flex flex-col gap-6">
        {#if data.offState === 'server'}
            {@const serverUrl = data.serverUrl}
            {#if serverUrl !== null}
                <Empty title="Image scanning is off for {data.serverName}." iconName="shield-alert">
                    <a class="button normal-case!" href={serverUrl} use:visit>Turn on</a>
                </Empty>
            {:else}
                <!-- Without the actions slot (a member): no empty action row under the description. -->
                <Empty title="Image scanning is off for {data.serverName}." description="Ask a team admin to turn it on." iconName="shield-alert" />
            {/if}
        {:else if data.offState === 'application'}
            <Empty title="Image scanning is off for this app." description="Turn on Scan this app in the settings below." iconName="shield-alert" />
        {:else}
            <!-- Main card (spec 15.7, 15.11): the status sentence and the one action first, then the images. -->
            <SettingsSection id="security-section" title="Image scan">
                {#snippet badges()}
                    {#if card?.badge}
                        <StatusBadge type={card.badgeType} label={card.badge} />
                    {/if}
                {/snippet}
                {#snippet actions()}
                    {#if data?.checkedAt}
                        <span class={muted} data-tooltip={data.checkedAt.title}>Checked {data.checkedAt.human}</span>
                    {/if}
                    {#if data?.canUpdate}
                        <Button isHighlighted={checkNeeded || (card === null && !data.isApplication)} class="normal-case!" onclick={scanNow}
                            loading={scanning} disabled={isScanning}>
                            <Reicon name="refresh" class="size-3.5" />
                            Scan now
                        </Button>
                    {/if}
                {/snippet}

                <div class="flex flex-col gap-4">
                    {#each data.errorMessages ?? [] as error, index (index)}
                        <Callout type="danger" title="The last scan could not run">
                            {error.message}
                            <ErrorLog detail={error.detail} />
                        </Callout>
                    {/each}

                    {#if isScanning}
                        <div class="flex flex-col divide-y divide-neutral-200 overflow-hidden rounded-lg border border-neutral-200 dark:divide-white/[0.06] dark:border-white/[0.08]"
                            role="status" aria-live="polite">
                            {#each data.checkpoints ?? [] as checkpoint (checkpoint.title)}
                                <CheckpointItem title={checkpoint.title} status={checkpoint.status} />
                            {/each}
                        </div>
                    {/if}

                    {#if card === null}
                        {#if !isScanning && (data.errorMessages ?? []).length === 0}
                            <Empty size="sm" title={data.isApplication ? 'Not scanned yet. The next deploy scans the image.' : 'Not scanned yet.'} />
                        {/if}
                    {:else if card.single && card.rows.length === 1}
                        <!-- One image: the open row without the list frame and without a second status (spec 15.11). -->
                        <SecurityImage row={card.rows[0]} single canUpdate={data.canUpdate} onrun={run} onremoveoverride={removeOverride} onopenfindings={openFindings} />
                    {:else}
                        {#if card.header !== null}
                            <p class="text-[15px] font-medium leading-6 text-neutral-950 dark:text-fg">{card.header}</p>
                        {/if}

                        <ul class="flex flex-col divide-y divide-neutral-200 rounded-lg border border-neutral-200 dark:divide-white/[0.06] dark:border-white/[0.08]" aria-label="Images">
                            {#each card.rows as row, index (row.key)}
                                {@const open = rowOpen(row.key, row.open)}
                                {@const bodyId = `security-image-${row.key}-body`}
                                <li>
                                    <div class="flex flex-col gap-2 px-3 py-2.5 sm:flex-row sm:items-center sm:gap-3">
                                        <button type="button" class="group flex min-w-0 flex-1 items-center gap-2 rounded-md text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-coollabs dark:focus-visible:outline-brand"
                                            onclick={() => (toggledRows[row.key] = !open)} aria-expanded={open ? 'true' : 'false'} aria-controls={bodyId}>
                                            <Reicon name="chevron-down" class={['size-3.5 shrink-0 text-neutral-500 transition-transform duration-[180ms] ease-[cubic-bezier(0.23,1,0.32,1)] motion-reduce:transition-none dark:text-fg-faint', !open && '-rotate-90']} />
                                            <span class="flex min-w-0 flex-col">
                                                {#if row.name !== null}
                                                    <span class="truncate text-[13px] font-medium text-neutral-950 dark:text-fg">{row.name}</span>
                                                    <code class="truncate font-mono text-[11px] text-neutral-500 dark:text-fg-faint" title={row.ref}>{row.ref}</code>
                                                {:else}
                                                    <code class="truncate font-mono text-[12px] text-neutral-900 dark:text-fg" title={row.ref}>{row.ref}</code>
                                                {/if}
                                            </span>
                                        </button>
                                        <div class="flex shrink-0 flex-wrap items-center gap-2 pl-5.5 sm:pl-0">
                                            {#if row.badge !== null}
                                                <StatusBadge type={row.badgeType} label={row.badge} />
                                            {:else}
                                                <span class={muted}>{row.status === 'ok' ? 'No action needed' : 'Not checked'}</span>
                                            {/if}
                                            {#if row.mergedWith !== null}
                                                <span class={muted}>Updated with {row.mergedWith}</span>
                                            {:else if row.primary !== null}
                                                <SecurityAction action={row.primary} primary={index === 0} onrun={run} />
                                            {/if}
                                        </div>
                                    </div>
                                    <!-- A check only the user can unblock (registry login, daily limit) shows also on a closed row. -->
                                    {#each row.versionNotes as versionNote, noteIndex (noteIndex)}
                                        <p class="-mt-1 truncate px-3 pb-2 text-[11px] text-neutral-500 sm:pl-8.5 dark:text-fg-faint" title={versionNote.text}>
                                            {versionNote.text}
                                            {#if versionNote.link !== null}
                                                <a href={versionNote.link} class="underline underline-offset-4 hover:text-neutral-950 dark:hover:text-fg" use:visit>Registry logins</a>
                                            {/if}
                                        </p>
                                    {/each}
                                    <!-- Height and opacity animate together (grid rows 0fr → 1fr). -->
                                    <div id={bodyId} inert={!open}
                                        class={['grid transition-[grid-template-rows,opacity] duration-[180ms] ease-[cubic-bezier(0.23,1,0.32,1)] motion-reduce:transition-none', open ? 'grid-rows-[1fr] opacity-100' : 'grid-rows-[0fr] opacity-0']}>
                                        <div class="min-h-0 overflow-hidden">
                                            <div class="px-3 pb-3 pt-1 sm:pl-8.5">
                                                <SecurityImage {row} single={false} canUpdate={data.canUpdate} onrun={run} onremoveoverride={removeOverride} onopenfindings={openFindings} />
                                            </div>
                                        </div>
                                    </div>
                                </li>
                            {/each}
                        </ul>
                    {/if}
                </div>
            </SettingsSection>

            {#if data.hasScans}
                {@const items = data.items ?? []}
                {@const pagination = data.pagination ?? { from: 0, to: 0, total: 0, currentPage: 1, lastPage: 1 }}
                {@const stateCounts = data.stateCounts ?? {}}
                <SettingsSection id="all-findings-section" title="All findings ({format(data.findingCount ?? 0)})" collapsible flush>
                    {#snippet actions()}
                        {#if data?.urls}
                            <ExportMenu count={data.shownCount ?? 0} exportUrl={data.urls.export} query={exportQuery} />
                        {/if}
                    {/snippet}

                    {#if data.truncated}
                        <div class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                            <Callout type="info" title="Too many results">Only part of the results is shown, with the problems that attackers are using first.</Callout>
                        </div>
                    {/if}

                    <TableToolbar class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                        {#snippet search()}
                            <TableSearch placeholder="Search by ID or package" bind:value={list.search} oninput={onSearch} loading={loading} />
                        {/snippet}

                        {#if !list.showIgnored}
                            <div class="inline-flex max-w-full flex-wrap items-center gap-0.5 rounded-lg bg-neutral-100 p-1 dark:bg-white/[0.04]" role="group" aria-label="Fix state">
                                {#each Object.entries(data.fixStates ?? {}) as [value, label] (value)}
                                    <button type="button" onclick={() => change({ fixState: value, showIgnored: false })} aria-pressed={list.fixState === value ? 'true' : 'false'}
                                        class="{segment} {list.fixState === value ? segmentActive : segmentIdle}">
                                        {label} <span class="tabular-nums">({format(stateCounts[value] ?? 0)})</span>
                                    </button>
                                {/each}
                            </div>
                        {/if}

                        <ImageSelect options={data.imageOptions ?? []} selected={list.images} onselect={selectImage} />

                        <TableFilter activeCount={list.severities.length} onreset={() => change({ severities: [] })}>
                            {#snippet children()}
                                <span class="px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint">Severity</span>
                                {#each data?.severityOptions ?? [] as option (option)}
                                    {@const selected = list.severities.includes(option)}
                                    <button type="button" class="listbox-option" role="option" aria-selected={selected ? 'true' : 'false'} onclick={() => toggleSeverity(option)}>
                                        <span>{capitalize(option)}</span>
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

                        {#if !list.showIgnored}
                            <div class="inline-flex items-center gap-0.5 rounded-lg bg-neutral-100 p-1 dark:bg-white/[0.04]" role="group" aria-label="Group results">
                                {#each [['package', 'By package'], ['cve', 'By CVE']] as [value, label] (value)}
                                    <button type="button" onclick={() => change({ view: value as ListState['view'] })} aria-pressed={list.view === value ? 'true' : 'false'}
                                        class="{segment} {list.view === value ? segmentActive : segmentIdle}">{label}</button>
                                {/each}
                            </div>
                        {/if}
                    </TableToolbar>

                    {#if list.showIgnored}
                        <div class="flex items-center justify-between gap-2 border-b border-neutral-200 px-4 py-2 dark:border-white/[0.08]">
                            <span class="text-[12px] font-medium text-neutral-700 dark:text-fg">Ignored</span>
                            <button type="button" class="text-[12px] font-medium text-coollabs hover:underline dark:text-brand-light" onclick={() => change({ showIgnored: false })}>Back to the results</button>
                        </div>
                    {/if}

                    <div class="relative">
                        <TableLoading {loading} />

                        {#if items.length === 0}
                            {#if !list.showIgnored && !data.hasFilters && list.fixState === 'fixed'}
                                <Empty size="sm" title="No finding has a fixed version.">
                                    {#if (stateCounts.no_fix ?? 0) > 0}
                                        <button type="button" class="button normal-case!" onclick={() => change({ fixState: 'no_fix', showIgnored: false })}>
                                            No fix yet ({format(stateCounts.no_fix ?? 0)})
                                        </button>
                                    {/if}
                                </Empty>
                            {:else if data.hasFilters}
                                <Empty size="sm" title="No matching findings" description="Try another search, or reset the filters." />
                            {:else}
                                <Empty size="sm" title={list.showIgnored ? 'No ignored findings.' : 'No findings in this group.'} />
                            {/if}
                        {:else if data.grouped}
                            <div class="data-table">
                                <div class={['data-table-header image-scan-packages-grid', data.showsImage && 'has-image']}>
                                    <span>Package</span>
                                    {#if data.showsImage}
                                        <span class="image-scan-secondary">Image</span>
                                    {/if}
                                    <span class="image-scan-secondary">Version</span>
                                    <span class="image-scan-severity-cell">Severity</span>
                                    <span class="image-scan-secondary">Findings</span>
                                    <span class="sr-only">Actions</span>
                                </div>
                                {#each groups as group (group.key)}
                                    {@const open = toggledRows[`package-${group.key}`] ?? false}
                                    <div class="border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                                        <div class={['data-table-row image-scan-packages-grid', data.showsImage && 'has-image']}>
                                            <div class="flex min-w-0 items-center gap-1.5">
                                                <button type="button" class="icon-button" onclick={() => (toggledRows[`package-${group.key}`] = !open)}
                                                    aria-expanded={open ? 'true' : 'false'} aria-label="Show the findings of {group.package}">
                                                    <Reicon name="chevron-down" class={['size-3.5 transition-transform duration-150', open ? 'rotate-0' : '-rotate-90']} />
                                                </button>
                                                <span class="truncate text-[12px] font-medium text-neutral-950 dark:text-fg" title={group.package}>{group.package}</span>
                                            </div>
                                            {#if data.showsImage}
                                                <span class="image-scan-secondary truncate {muted}" title={group.image}>{group.image}</span>
                                            {/if}
                                            <span class="image-scan-secondary min-w-0 truncate font-mono text-[11px] text-neutral-600 dark:text-fg-dim"
                                                title="{group.version}{group.fixed ? ` → ${group.fixed}` : ''}">
                                                {group.version}{#if group.fixed}{' → '}{group.fixed}{/if}
                                            </span>
                                            <span class="image-scan-severity-cell flex min-w-0 flex-wrap items-center gap-1">
                                                <SeverityBadge severity={group.severity} />
                                                {#if group.kev}
                                                    <span data-tooltip="Attackers are using this, according to CISA.">
                                                        <StatusBadge type="error" label="Known exploited" />
                                                    </span>
                                                {/if}
                                            </span>
                                            <span class="image-scan-secondary text-[12px] tabular-nums text-neutral-600 dark:text-fg-dim">{format(group.count)}</span>
                                            <span class="flex justify-end">
                                                {#if data.canUpdate}
                                                    <button type="button" class="icon-button" data-tooltip="Ignore package" aria-label="Ignore {group.package}"
                                                        onclick={() => openIgnore({ target: group.package, kind: 'package', owner: group.owner, neverAllowed: group.neverAllowed })}>
                                                        <Reicon name="eye-off2" class="size-3.5" />
                                                    </button>
                                                {/if}
                                            </span>
                                        </div>
                                        {#if open}
                                            <div class="border-t border-neutral-200 bg-neutral-50/60 dark:border-white/[0.06] dark:bg-white/[0.015]">
                                                {#each group.rows as row (row.key)}
                                                    <FindingRow {row} nested showsImage={data.showsImage} canUpdate={data.canUpdate} onignore={openIgnore} />
                                                {/each}
                                            </div>
                                        {/if}
                                    </div>
                                {/each}
                            </div>
                        {:else}
                            <div class="data-table">
                                <div class={['data-table-header image-scan-findings-grid', data.showsImage && 'has-image']}>
                                    <span>Finding</span>
                                    <span class="image-scan-secondary">Package</span>
                                    {#if data.showsImage}
                                        <span class="image-scan-secondary">Image</span>
                                    {/if}
                                    <span class="image-scan-secondary">Version</span>
                                    <span class="image-scan-severity-cell">Severity</span>
                                    <span class="sr-only">Actions</span>
                                </div>
                                {#each findingRows as row (row.key)}
                                    <FindingRow {row} showsImage={data.showsImage} canUpdate={data.canUpdate} onignore={openIgnore} />
                                {/each}
                            </div>
                        {/if}
                    </div>

                    {#if data.groupedFindingCount != null && pagination.total > 0}
                        <p class="border-t border-neutral-200 px-4 py-2.5 {muted} tabular-nums dark:border-white/[0.08]">
                            {plural(data.groupedFindingCount, 'finding')} in {plural(pagination.total, 'package')}
                        </p>
                    {/if}

                    <TablePagination {...pagination} {loading} onprevious={() => setPage(pagination.currentPage - 1)} onnext={() => setPage(pagination.currentPage + 1)}>
                        {#snippet pageSize()}
                            <PageSizeSelect selected={list.perPage} storageKey="coolify.page-size.image-scan-findings" onapply={(size) => change({ perPage: size })} />
                        {/snippet}
                    </TablePagination>

                    {#if (data.ignoredCount ?? 0) > 0 && !list.showIgnored}
                        <div class="border-t border-neutral-200 px-4 py-2.5 dark:border-white/[0.08]">
                            <button type="button" class="text-[12px] font-medium text-coollabs hover:underline dark:text-brand-light"
                                onclick={() => change({ showIgnored: true })}>{format(data.ignoredCount ?? 0)} ignored</button>
                        </div>
                    {/if}
                </SettingsSection>
            {/if}

            {#if data.canUpdate}
                <IgnoreModal bind:this={ignoreModal} canIgnoreForTeam={data.canIgnoreForTeam ?? false} onsubmit={ignore} />
            {/if}
        {/if}
    </div>
{/if}
