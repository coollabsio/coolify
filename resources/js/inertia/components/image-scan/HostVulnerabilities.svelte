<script lang="ts" module>
    export type HostFindingRow = {
        key: string;
        displayId: string;
        signal: 'exploited' | 'likely' | null;
        title: string | null;
        summary: string | null;
        package: string;
        version: string;
        fixedIn: string | null;
        kernelStatus: 'fixed_after_reboot' | 'runs_after_reboot' | string | null;
        isOtherKernel: boolean;
        isOldKernel: boolean;
        fixingUpdates: { package: string; newVersion: string }[];
        isOwnUpdate: boolean;
        updateRiskLabels: string[];
        severity: string;
        cvssScore: string | null;
        kev: boolean;
        likelihood: string | null;
        aliases: string[];
        advisoryUrl: string | null;
    };

    export type HostListState = { search: string; sortBy: string; showOtherKernels: boolean; page: number; perPage: number };

    /** The JSON of Web\Server\ServerImageScanningController::hostState(). */
    export type HostState = {
        state: HostListState;
        canUpdate: boolean;
        hostScanRunning: boolean;
        hostScanAvailable: boolean;
        hasHostScan: boolean;
        summary: Record<string, number> | null;
        scanError: string | null;
        scanErrorDetail: string | null;
        scannedAt: { human: string; title: string } | null;
        findingsTruncated: boolean;
        hasResult: boolean;
        rebootRequired: boolean;
        fixedAfterRebootCount: number;
        runningKernel: string | null;
        bootKernel: string | null;
        otherKernelCount: number;
        hasOldKernels: boolean;
        removeUnusedSupported: boolean;
        eol: { name: string; version: string } | null;
        hostFindingsCount: number;
        shownCount: number;
        pagination: { from: number; to: number; total: number; currentPage: number; lastPage: number };
        items: HostFindingRow[];
    };
</script>

<script lang="ts">
    // livewire:server.security.host-vulnerabilities (Livewire\Server\Security\HostVulnerabilities with
    // livewire/server/security/host-vulnerabilities.blade.php): the vulnerabilities in the operating system packages of
    // a server, with the scan, the package updates, the reboot, and the export.
    //
    // Props:
    //   initial      the state of ServerImageScanningController::hostState() for the first render
    //   serverUuid   the server uuid (the ServerPatchCheckFinished event of this server reloads the list)
    //   serverName   the server name (the reboot confirmation text)
    //   activityUrl  serverLayout.urls.activity (append /{activityId}) for the package update logs
    //   urls         host: GET state (+ /export, /scan, /update-package); reboot and removeUnused: the endpoints of the
    //                Patching page (ServerSecurityPatchesController)
    import { page } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import { livePoll } from '@/lib/livePoll';
    import ActivityLog from '@/components/server/ActivityLog.svelte';
    import { listenTeamEvent, requestJson, showToasts, type ServerToast } from '@/components/server/api';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import ProcessDialog from '@/components/ui/ProcessDialog.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import TableSearch from '@/components/ui/table/Search.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import { toast, type ToastType } from '@/lib/toast';
    import ErrorLog from './ErrorLog.svelte';
    import ExportMenu from './ExportMenu.svelte';
    import SeverityBadge from './SeverityBadge.svelte';

    let { initial, serverUuid, serverName, activityUrl, urls }: {
        initial: HostState;
        serverUuid: string;
        serverName: string;
        activityUrl: string;
        urls: { host: string; reboot: string; removeUnused: string };
    } = $props();

    // svelte-ignore state_referenced_locally (the state of mount(); each answer replaces it)
    let data = $state<HostState>(initial);
    // svelte-ignore state_referenced_locally
    let list = $state<HostListState>({ ...initial.state });
    let loading = $state(false);
    let scanning = $state(false);
    let openRows = $state<Record<string, boolean>>({});
    let logsOpen = $state(false);
    let logsUrl = $state<string | null>(null);
    let requestId = 0;
    let searchTimer: ReturnType<typeof setTimeout> | undefined;

    function query(): string {
        const params = new URLSearchParams({
            search: list.search,
            sortBy: list.sortBy,
            showOtherKernels: list.showOtherKernels ? '1' : '0',
            page: String(list.page),
            perPage: String(list.perPage),
        });

        return params.toString();
    }

    async function load(): Promise<void> {
        const id = ++requestId;
        loading = true;
        try {
            const next = await requestJson<HostState>(`${urls.host}?${query()}`);
            if (next && id === requestId) {
                data = next;
                list = { ...next.state };
            }
        } finally {
            if (id === requestId) {
                loading = false;
            }
        }
    }

    // The list properties reset the page (updatedSearch, updatedShowOtherKernels, updatedPerPage, sortFindings).
    function reload(): void {
        list.page = 1;
        load();
    }

    function onSearch(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(reload, 300);
    }

    async function scanHostPackages(): Promise<void> {
        scanning = true;
        try {
            const answer = await requestJson<{ toasts?: ServerToast[]; host?: HostState }>(`${urls.host}/scan?${query()}`, { method: 'POST' });
            if (answer) {
                showToasts(answer.toasts);
                if (answer.host) {
                    data = answer.host;
                }
            }
        } finally {
            scanning = false;
        }
    }

    function openLogs(activityId: number): void {
        logsUrl = `${activityUrl}/${activityId}`;
        logsOpen = true;
    }

    type JsonToast = { type: ToastType; title: string; description?: string };

    /** An action that starts a remote process answers {activityId}, or a toast when it did not start. */
    async function startProcess(url: string, payload: Record<string, unknown> = {}): Promise<void> {
        const answer = await requestJson<{ activityId?: number; toast?: JsonToast; toasts?: ServerToast[] }>(url, { method: 'POST', data: payload });
        if (answer?.activityId !== undefined) {
            openLogs(answer.activityId);
            return;
        }
        if (answer?.toast) {
            toast(answer.toast.type, answer.toast.title, answer.toast.description ?? '');
        }
        showToasts(answer?.toasts);
    }

    async function reboot(): Promise<void> {
        const answer = await requestJson<{ toast?: JsonToast }>(urls.reboot, { method: 'POST' });
        if (answer?.toast) {
            toast(answer.toast.type, answer.toast.title, answer.toast.description ?? '');
        }
    }

    const updatePackage = (pkg: string): Promise<void> => startProcess(`${urls.host}/update-package`, { package: pkg });

    // HostVulnerabilities::scanFinished(): the scan of this server (or of an unknown server) finished. ImageScanUpdated
    // of this server: the scanner of the server changed its state (PrepareImageScannerJob).
    const teamId = $derived((page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id);
    $effect(() => {
        const id = teamId;
        return untrack(() => {
            const stops = [
                listenTeamEvent(id, 'ServerPatchCheckFinished', (event) => {
                    if (event.serverUuid === null || event.serverUuid === undefined || event.serverUuid === serverUuid) {
                        load();
                    }
                }),
                listenTeamEvent(id, 'ImageScanUpdated', (event) => {
                    if (event.resourceUuid === serverUuid) {
                        load();
                    }
                }),
            ];
            return () => stops.forEach((stop) => stop());
        });
    });

    // wire:poll.10s="loadResult" while the scan runs. The scan ends with ServerPatchCheckFinished, which the listeners
    // above handle also while no scan runs, so the poll subscribes no event of its own.
    $effect(() => {
        if (!data.hostScanRunning) {
            return;
        }
        return untrack(() => livePoll({ refresh: load, interval: 10_000 }));
    });

    const summary = $derived(data.summary);
    const relevantTotal = $derived(summary ? ['critical', 'high', 'medium', 'low', 'unknown'].reduce((total, key) => total + (summary[key] ?? 0), 0) : 0);
    const plural = (count: number): string => (count === 1 ? 'vulnerability' : 'vulnerabilities');
    const showsActions = $derived(data.hostFindingsCount > 0 || data.hostScanAvailable);
</script>

{#snippet badges()}
    {#if data.scanError && !data.hostScanRunning}
        <StatusBadge status="Scan failed" type="error" />
    {/if}
    {#if summary}
        {#each ['critical', 'high'] as severity (severity)}
            {#if (summary[severity] ?? 0) > 0}
                <SeverityBadge {severity} count={summary[severity]} />
            {/if}
        {/each}
        {#if (summary.exploited ?? 0) > 0}
            <StatusBadge status={`${summary.exploited} exploited`} type="error" />
        {/if}
        {#if relevantTotal === 0}
            <StatusBadge status="No relevant problems" type="success" />
        {/if}
    {:else if !data.hostScanAvailable}
        <StatusBadge status="Off" type="neutral" />
    {:else if !data.hostScanRunning}
        <StatusBadge status="Not scanned yet" type="neutral" />
    {/if}
{/snippet}

{#snippet actions()}
    {#if data.hostFindingsCount > 0}
        <div class="w-56">
            <TableSearch placeholder="Search by ID or package" bind:value={list.search} oninput={onSearch} loading={loading && list.search !== ''} />
        </div>
        <ExportMenu count={data.shownCount} exportUrl={`${urls.host}/export`}
            query={{ search: list.search, sortBy: list.sortBy, showOtherKernels: list.showOtherKernels }} />
    {/if}
    {#if data.hostScanAvailable && data.canUpdate}
        <Button onclick={scanHostPackages} disabled={data.hostScanRunning} loading={scanning}>
            {#if data.hostScanRunning}
                <Loading compact />
                Scanning…
            {:else}
                <Reicon name="refresh" class="size-3.5" />
                Scan now
            {/if}
        </Button>
    {/if}
{/snippet}

<div>
    <ProcessDialog title="Package Update Logs" closeWithX size="xl" bind:open={logsOpen} onclose={() => (logsUrl = null)}>
        {#snippet content()}
            <div class="flex h-full min-h-0 flex-col">
                <ActivityLog url={logsUrl} fullHeight />
            </div>
        {/snippet}
    </ProcessDialog>
    <SettingsSection id="server-host-vulnerabilities-section" title="Vulnerabilities"
        helper="Known vulnerabilities in the operating system packages of this server. Coolify scans them with the image scanner at each image rescan and after a package update. Problems that the distribution does not fix are not shown."
        flush {badges} actions={showsActions ? actions : undefined}>
        {#if !data.hostScanAvailable && !data.hasHostScan}
            <div class="p-4">
                <Empty size="sm" iconName="shield-alert" title={`Image scanning is off for ${serverName}.`}
                    description="Enable image scanning below to also scan the operating system packages of this server.">
                    <a class="text-[13px] font-medium underline" href="#server-image-scanning-section">Image scanning settings</a>
                </Empty>
            </div>
        {:else}
            <div class="flex flex-col gap-3 p-4">
                <div class="flex flex-wrap items-center gap-2 text-sm text-neutral-600 dark:text-fg-dim">
                    <span>
                        Last scan:
                        {#if data.scannedAt}
                            <span title={data.scannedAt.title}>{data.scannedAt.human}</span>
                        {:else}
                            never
                        {/if}
                    </span>
                    {#if summary}
                        {#if (summary.medium ?? 0) > 0}
                            <SeverityBadge severity="medium" count={summary.medium} />
                        {/if}
                        {#if (summary.fixable ?? 0) > 0}
                            <StatusBadge status={`${summary.fixable} fixed by an update`} type="warning" />
                        {/if}
                    {/if}
                </div>
                {#if data.hostFindingsCount > 0 && (data.findingsTruncated || !data.hasResult)}
                    <p class="text-[12px] text-neutral-500 dark:text-fg-faint">
                        {#if data.findingsTruncated}
                            Only the most important vulnerabilities of a larger result are shown.
                        {/if}
                        {#if !data.hasResult}
                            Run "Check for updates" to see which packages have an update.
                        {/if}
                    </p>
                {/if}

                {#if data.rebootRequired}
                    <Callout type="warning" title="Reboot required">
                        <div class="flex flex-wrap items-center justify-between gap-3">
                            <span>
                                {#if data.fixedAfterRebootCount > 0}
                                    The server runs kernel <span class="font-mono">{data.runningKernel}</span>, which has {data.fixedAfterRebootCount}
                                    listed {plural(data.fixedAfterRebootCount)}. The fixed kernel
                                    <span class="font-mono">{data.bootKernel}</span> is installed and is the boot kernel. Reboot the server to start it.
                                {:else if data.runningKernel && data.bootKernel && data.bootKernel !== data.runningKernel}
                                    Kernel <span class="font-mono">{data.bootKernel}</span> is installed and starts after a reboot. The server now runs
                                    <span class="font-mono">{data.runningKernel}</span>. No listed vulnerability needs this reboot.
                                {:else}
                                    Some installed updates apply only after a reboot.
                                {/if}
                            </span>
                            {#if data.canUpdate}
                                <ModalConfirmation title="Reboot server?" buttonTitle="Reboot server" isErrorButton
                                    warningMessage="The containers on this server stop until the server is back."
                                    actions={[
                                        'The server reboots in a few seconds.',
                                        'All containers on this server stop, and the containers with a restart policy start again after the reboot.',
                                        'The server is not reachable for a few minutes.',
                                    ]}
                                    confirmationText={serverName} confirmationLabel="Enter the server name to confirm"
                                    shortConfirmationLabel="Server name" confirmWithPassword={false} step2ButtonText="Reboot server"
                                    onsubmit={async () => { await reboot(); return true; }} />
                            {/if}
                        </div>
                    </Callout>
                {/if}
                {#if data.otherKernelCount > 0}
                    <div class="flex flex-wrap items-center gap-x-3 gap-y-2 text-[12px] text-neutral-500 dark:text-fg-faint">
                        <span>{data.otherKernelCount} {plural(data.otherKernelCount)} in installed kernels that do not run {list.showOtherKernels ? 'shown' : 'hidden'}. No risk now.</span>
                        <button type="button" onclick={() => { list.showOtherKernels = !list.showOtherKernels; reload(); }} class="cursor-pointer font-medium underline underline-offset-4">
                            {list.showOtherKernels ? 'Hide' : 'Show'}
                        </button>
                        {#if data.hasOldKernels && data.canUpdate && data.removeUnusedSupported}
                            <ModalConfirmation title="Remove unused packages?" buttonTitle="Remove old kernels"
                                actions={[
                                    'Removes packages that nothing needs anymore, and old kernels.',
                                    'The running kernel and the newest kernel stay installed.',
                                ]}
                                warningMessage="Coolify cannot restore removed packages. Check the logs when it is done."
                                confirmWithText={false} confirmWithPassword={false} step2ButtonText="Remove"
                                onsubmit={async () => { await startProcess(urls.removeUnused); return true; }} />
                        {/if}
                    </div>
                {/if}
                {#if data.scanError}
                    <Callout type="danger" title="The last scan failed">
                        {data.scanError}
                        {#if data.canUpdate}
                            <ErrorLog detail={data.scanErrorDetail} />
                        {/if}
                    </Callout>
                {/if}
                {#if data.eol}
                    <Callout type="warning" title="Operating system is end of life">
                        {data.eol.name} {data.eol.version} gets no
                        security updates anymore. Upgrade the operating system of this server.
                    </Callout>
                {/if}
                {#if data.scannedAt && data.hostFindingsCount === 0}
                    <Empty size="sm" title="No relevant vulnerabilities"
                        description="The installed packages have no critical, high, or exploited vulnerabilities."
                        iconName="check-circle" />
                {/if}
            </div>

            {#if data.hostFindingsCount > 0 && data.items.length === 0}
                <div class="border-t border-neutral-200 p-6 dark:border-white/[0.08]">
                    <Empty size="sm" title="No matching vulnerabilities"
                        description="Try another ID or package, or clear the search." iconName="search" />
                </div>
            {:else if data.hostFindingsCount > 0}
                <div class="data-table">
                    <div class="data-table-header host-vulnerabilities-table-grid">
                        <SortHeader label="Vulnerability" asc="vulnerability_asc" desc="vulnerability_desc" bind:sortBy={list.sortBy} then={reload} />
                        <SortHeader label="Package" asc="package_asc" desc="package_desc" bind:sortBy={list.sortBy} then={reload} />
                        <SortHeader label="Fixed in" asc="fixed_asc" desc="fixed_desc" bind:sortBy={list.sortBy} then={reload} />
                        <div class="flex justify-end">
                            <SortHeader label="Severity" asc="severity_asc" desc="severity_desc" first="desc" bind:sortBy={list.sortBy} then={reload} />
                        </div>
                        <span class="text-right">Action</span>
                    </div>
                    {#each data.items as finding (finding.key)}
                        {@const open = openRows[finding.key] ?? false}
                        <div class="border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
                            <div onclick={() => (openRows[finding.key] = !open)}
                                class="data-table-row host-vulnerabilities-table-grid w-full cursor-pointer text-left hover:bg-neutral-50 dark:hover:bg-white/[0.03]">
                                <div class="flex min-w-0 items-start gap-1.5">
                                    <Reicon name="chevron-down" class={['mt-0.5 size-3.5 shrink-0 text-neutral-500 transition-transform duration-150 dark:text-fg-faint', open ? 'rotate-0' : '-rotate-90'].join(' ')} />
                                    <div class="min-w-0">
                                        <p class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
                                            <button type="button" onclick={(event) => { event.stopPropagation(); openRows[finding.key] = !open; }} aria-expanded={open ? 'true' : 'false'}
                                                aria-label={`Show details of ${finding.displayId}`}
                                                class="shrink-0 cursor-pointer font-mono text-[12px] text-neutral-950 dark:text-fg">{finding.displayId}</button>
                                            {#if finding.signal === 'exploited'}
                                                <StatusBadge status="Exploited" type="error" />
                                            {:else if finding.signal === 'likely'}
                                                <StatusBadge status="Likely exploited" type="warning" />
                                            {/if}
                                        </p>
                                        {#if finding.title}
                                            <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">{finding.title}</p>
                                        {/if}
                                    </div>
                                </div>
                                <div class="min-w-0">
                                    <p class="truncate font-mono text-[12px] text-neutral-700 dark:text-fg-dim">{finding.package}</p>
                                    <p class="mt-0.5 truncate text-[10px] text-neutral-500 dark:text-fg-faint">Installed: {finding.version}</p>
                                </div>
                                <div class="flex min-w-0 flex-col items-start gap-1">
                                    <span class="truncate font-mono text-[12px] text-neutral-700 dark:text-fg-dim">{finding.fixedIn ?? 'No fix yet'}</span>
                                    {#if finding.kernelStatus === 'fixed_after_reboot'}
                                        <StatusBadge status="Fix installed, reboot needed" type="warning" />
                                    {:else if finding.isOldKernel}
                                        <StatusBadge status="Kernel not running" type="neutral" />
                                    {:else if finding.kernelStatus === 'runs_after_reboot'}
                                        <StatusBadge status="Runs after the reboot" type="neutral" />
                                    {/if}
                                    {#if finding.fixingUpdates.length > 0}
                                        <StatusBadge status={finding.isOwnUpdate ? `Update available: ${finding.fixingUpdates[0].newVersion}` : 'Kernel update available'} type="success" />
                                    {/if}
                                    {#each finding.updateRiskLabels as riskLabel (riskLabel)}
                                        <span class="flex items-center gap-1 text-[10px] text-neutral-500 dark:text-fg-faint">
                                            <Reicon name="alert-triangle" class="size-3 shrink-0 text-red-500" />
                                            {riskLabel}
                                        </span>
                                    {/each}
                                </div>
                                <div class="flex justify-end">
                                    <SeverityBadge severity={finding.severity} />
                                </div>
                                <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
                                <div class="flex justify-end" onclick={(event) => event.stopPropagation()}>
                                    {#if finding.fixingUpdates.length > 0 && data.canUpdate}
                                        {#if finding.updateRiskLabels.length > 0}
                                            <ModalConfirmation title={`Update ${finding.isOwnUpdate ? finding.package : 'the kernel'}?`} buttonTitle="Update"
                                                actions={[`Coolify updates ${finding.fixingUpdates.map((update) => update.package).join(', ')}.`, ...finding.updateRiskLabels]}
                                                warningMessage="Coolify cannot roll back a package update. Check the update logs when it is done."
                                                confirmWithText={false} confirmWithPassword={false} step2ButtonText="Update"
                                                onsubmit={async () => { await updatePackage(finding.package); return true; }} />
                                        {:else}
                                            <Button onclick={() => updatePackage(finding.package)}>
                                                Update
                                            </Button>
                                        {/if}
                                    {/if}
                                </div>
                            </div>
                            {#if open}
                                <dl class="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-x-3 gap-y-1.5 px-4 pb-4 sm:grid-cols-[8rem_minmax(0,1fr)] sm:pl-9 text-[12px] text-neutral-700 dark:text-fg-dim">
                                    {#if finding.summary}
                                        <dd class="col-span-2 mb-1 max-w-3xl leading-5">{finding.summary}</dd>
                                    {/if}
                                    <dt class="text-neutral-500 dark:text-fg-faint">Package</dt>
                                    <dd class="min-w-0 break-all font-mono">{finding.package}</dd>
                                    <dt class="text-neutral-500 dark:text-fg-faint">Installed</dt>
                                    <dd class="min-w-0 break-all font-mono">{finding.version}</dd>
                                    <dt class="text-neutral-500 dark:text-fg-faint">Fixed in</dt>
                                    <dd class="min-w-0 break-all font-mono">{finding.fixedIn ?? 'No fix yet'}</dd>
                                    {#if finding.fixingUpdates.length > 0}
                                        <dt class="text-neutral-500 dark:text-fg-faint">Update</dt>
                                        <dd class="min-w-0 break-words">
                                            {#each finding.fixingUpdates as update (update.package)}
                                                <span class="block break-all font-mono">{update.package} {update.newVersion}</span>
                                            {/each}
                                            {#if finding.updateRiskLabels.length > 0}
                                                <span class="block">{finding.updateRiskLabels.join('. ')}.</span>
                                            {/if}
                                        </dd>
                                    {/if}
                                    {#if finding.kernelStatus !== null || finding.isOtherKernel}
                                        <dt class="text-neutral-500 dark:text-fg-faint">Kernel</dt>
                                        <dd class="min-w-0 break-words">
                                            {#if finding.kernelStatus === 'fixed_after_reboot'}
                                                The server runs kernel <span class="font-mono">{data.runningKernel}</span>. The kernel that starts after a reboot has the fix. Reboot the server to use it.
                                            {:else if finding.isOldKernel}
                                                No risk now: the server does not run this kernel (it runs <span class="font-mono">{data.runningKernel}</span>).
                                            {:else}
                                                This kernel is installed, but the server runs it only after a reboot.
                                            {/if}
                                        </dd>
                                    {/if}
                                    {#if finding.cvssScore !== null}
                                        <dt class="text-neutral-500 dark:text-fg-faint">CVSS score</dt>
                                        <dd>{finding.cvssScore}</dd>
                                    {/if}
                                    {#if finding.kev}
                                        <dt class="text-neutral-500 dark:text-fg-faint">Exploited</dt>
                                        <dd>Attackers are using this, according to CISA.</dd>
                                    {:else if finding.likelihood !== null}
                                        <dt class="text-neutral-500 dark:text-fg-faint">Exploit likelihood</dt>
                                        <dd>{finding.likelihood}</dd>
                                    {/if}
                                    {#if finding.aliases.length > 0}
                                        <dt class="text-neutral-500 dark:text-fg-faint">Also known as</dt>
                                        <dd class="min-w-0 break-all font-mono">{finding.aliases.join(', ')}</dd>
                                    {/if}
                                    {#if finding.advisoryUrl !== null}
                                        <dt class="text-neutral-500 dark:text-fg-faint">Advisory</dt>
                                        <dd><a href={finding.advisoryUrl} target="_blank" rel="noopener noreferrer" class="font-medium underline underline-offset-4">Open {finding.displayId}</a></dd>
                                    {/if}
                                </dl>
                            {/if}
                        </div>
                    {/each}
                    <TablePagination from={data.pagination.from} to={data.pagination.to} total={data.pagination.total}
                        currentPage={data.pagination.currentPage} lastPage={data.pagination.lastPage} {loading}
                        onprevious={() => { list.page = Math.max(1, list.page - 1); load(); }}
                        onnext={() => { list.page = list.page + 1; load(); }}>
                        {#snippet pageSize()}
                            <PageSizeSelect selected={list.perPage} storageKey="coolify.page-size.server-host-vulnerabilities"
                                onapply={(size) => { if (size !== list.perPage) { list.perPage = size; reload(); } }} />
                        {/snippet}
                    </TablePagination>
                </div>
            {/if}
        {/if}
    </SettingsSection>
</div>
