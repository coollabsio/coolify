<script lang="ts">
    // livewire/image-scan/server-image-scanning.blade.php (Web\Server\ServerImageScanningController): the "Image scanning"
    // card with the scanner state, the scanner limits, and the scan rules of the server (ScanSettings, embedded), then
    // the vulnerabilities of the operating system packages (livewire:server.security.host-vulnerabilities).
    import { page } from '@inertiajs/svelte';
    import HostVulnerabilities, { type HostState } from '@/components/image-scan/HostVulnerabilities.svelte';
    import ScanSettings, { type ScanSettingsState } from '@/components/image-scan/ScanSettings.svelte';
    import CheckpointItem, { type CheckpointStatus } from '@/components/server/CheckpointItem.svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import { listenTeamEvent, requestJson, showToasts, type ServerToast } from '@/components/server/api';
    import type { ServerLayoutData } from '@/components/server/types';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';

    type Limits = { scannerMemoryMb: string; scannerSyftTimeout: string; scannerGrypeTimeout: string; scannerCpus: string; rescanDays: string };
    type Scanning = {
        enabled: boolean;
        canUpdate: boolean;
        memoryLimit: string;
        memoryOptions: ListboxOption[];
        timeoutOptions: ListboxOption[];
        cpuOptions: ListboxOption[];
        rescanOptions: ListboxOption[];
        prepareState: string | null;
        failedStep: string | null;
        registries: string;
        diskUsed: string | null;
        hasScannerData: boolean;
        toolVersions: string;
        builtAtHuman: string | null;
        cpuLimit: number | string;
        limits: Limits;
    };

    let { serverLayout, scanning: initialScanning, host, scanSettings, urls }: {
        serverLayout: ServerLayoutData;
        scanning: Scanning;
        host: HostState;
        scanSettings: { scopeUuid: string; initial: ScanSettingsState };
        urls: { scanning: string; host: string; reboot: string; removeUnused: string };
    } = $props();

    // svelte-ignore state_referenced_locally (the state of mount(); the answers of the endpoints replace it)
    let scanning = $state(initialScanning);
    // svelte-ignore state_referenced_locally
    let limits = $state<Limits>({ ...initialScanning.limits });
    let limitErrors = $state<Record<string, string>>({});
    let busy = $state<string | null>(null);

    function apply(next: Scanning): void {
        scanning = next;
        limits = { ...next.limits };
    }

    async function post(action: string, data: Record<string, unknown> = {}): Promise<void> {
        busy = action;
        try {
            const answer = await requestJson<{ toasts?: ServerToast[]; scanning?: Scanning }>(`${urls.scanning}/${action}`, { method: 'POST', data });
            if (answer) {
                showToasts(answer.toasts);
                if (answer.scanning) {
                    apply(answer.scanning);
                }
            }
        } finally {
            busy = null;
        }
    }

    // The updatedScanner*() hooks (onChange="$commit"): a validation error shows under the field.
    function saveLimit(field: keyof Limits) {
        return async (value: ListboxValue): Promise<void> => {
            const response = await fetch(`${urls.scanning}/limit`, {
                method: 'POST',
                credentials: 'same-origin',
                headers: {
                    Accept: 'application/json',
                    'Content-Type': 'application/json',
                    'X-Requested-With': 'XMLHttpRequest',
                    'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
                },
                body: JSON.stringify({ field, value: value === null ? '' : String(value) }),
            }).catch(() => null);
            if (!response) {
                return;
            }
            const answer = (await response.json().catch(() => ({}))) as { toasts?: ServerToast[]; scanning?: Scanning; errors?: Record<string, string[]>; message?: string };
            if (response.status === 422 && answer.errors) {
                limitErrors = Object.fromEntries(Object.entries(answer.errors).map(([key, messages]) => [key, messages[0]]));
                return;
            }
            if (!response.ok) {
                showToasts([['error', null, answer.message ?? 'Something went wrong.']]);
                return;
            }
            limitErrors = {};
            showToasts(answer.toasts);
            if (answer.scanning) {
                apply(answer.scanning);
            }
        };
    }

    // ServerImageScanning::scanUpdated(): the scanner preparation of this server changed.
    const teamId = $derived((page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id);
    $effect(() => listenTeamEvent(teamId, 'ImageScanUpdated', (event) => {
        if (event.resourceUuid === serverLayout.uuid && event.scanUuid === 'prepare') {
            requestJson<Scanning>(urls.scanning).then((next) => next && apply(next));
        }
    }));

    const costText = $derived(`Scans use up to ${scanning.cpuLimit} CPU and ${scanning.memoryLimit} of memory while they run. The vulnerability database and scanner images use about 4.5 GB of disk space. Allow extra space for saved package lists and temporary space for one image.`);
    const pullState = $derived.by((): CheckpointStatus => {
        switch (scanning.prepareState) {
            case 'pulling':
                return 'running';
            case 'updating_database':
            case 'ready':
                return 'success';
            case 'failed':
                return ['pulling', 'setup', 'connection', 'busy'].includes(scanning.failedStep ?? '') ? 'error' : 'success';
            default:
                return 'idle';
        }
    });
    const databaseState = $derived.by((): CheckpointStatus => {
        switch (scanning.prepareState) {
            case 'pulling':
                return 'pending';
            case 'updating_database':
                return 'running';
            case 'ready':
                return 'success';
            case 'failed':
                return scanning.failedStep === 'updating_database' ? 'error' : 'pending';
            default:
                return 'idle';
        }
    });
    const sectionHelperLines = $derived([
        'Scan the images on this server for known vulnerabilities before and after deployments, and again at each rescan. Coolify also scans the operating system packages of the server at each rescan.',
        `Scanner tools: ${scanning.toolVersions}.`,
        'Coolify downloads the latest vulnerability database at each rescan, between 02:00 and 05:00 server time, and before a scan when the database is older than 3 days.'
            + (scanning.builtAtHuman ? ` Database built ${scanning.builtAtHuman}.` : ''),
        scanning.diskUsed ? `Disk used by scanner data: ${scanning.diskUsed}.` : null,
        costText,
    ].filter((line): line is string => Boolean(line)));
    const pullDescription = $derived({
        running: 'Pulling the scanner images.',
        success: 'The scanner images are on this server.',
        error: {
            setup: 'Coolify could not set up the scanner storage on the server. Check that the SSH user can run Docker commands.',
            connection: 'Coolify could not connect to the server. Check that the server is reachable, then try again.',
            busy: 'A scan used the server the whole time. Try again when the scans are complete.',
        }[scanning.failedStep ?? ''] ?? `Coolify could not pull the scanner images. Check that the server can reach ${scanning.registries}.`,
    }[pullState as 'running' | 'success' | 'error'] ?? 'Not done yet.');
    const databaseDescription = $derived({
        running: 'Downloading the vulnerability database.',
        success: scanning.builtAtHuman ? `Database built ${scanning.builtAtHuman}.` : 'The vulnerability database is up to date.',
        error: 'Coolify could not download the vulnerability database.',
    }[databaseState as 'running' | 'success' | 'error'] ?? 'Not done yet.');
</script>

{#snippet sectionHelper()}
    {#each sectionHelperLines as line, index (index)}{#if index > 0}<br><br>{/if}{line}{/each}
{/snippet}

{#snippet askAdmin()}
    <span class="text-[13px] text-neutral-500 dark:text-fg-faint">Ask a team admin to turn it
        on.</span>
{/snippet}

<ServerLayout {serverLayout} activeMenu="security" activeSubMenu="vulnerabilities">
    <div class="application-settings-form flex w-full min-w-0 flex-col gap-6">
        <SettingsSection id="server-image-scanning-section" title="Image scanning" helper={sectionHelper}>
            {#snippet actions()}
                {#if scanning.canUpdate}
                    {#if scanning.enabled && (scanning.prepareState === null || scanning.prepareState === 'failed')}
                        <Button onclick={() => post('prepare')} loading={busy === 'prepare'}>
                            {scanning.prepareState === 'failed' ? 'Try again' : 'Get scanner'}
                        </Button>
                    {/if}
                    <!-- Disabling forgets the cached state, but the files stay on the server. -->
                    {#if !scanning.enabled || scanning.hasScannerData}
                        <ModalConfirmation title="Delete scanner data?" buttonTitle="Delete scanner data" isErrorButton
                            temporaryDisableTwoStepConfirmation confirmWithText={false} confirmWithPassword={false}
                            actions={[
                                'Coolify removes the stored SBOMs, the vulnerability database, and the scanner images from this server.',
                                'Scan results in Coolify stay. The next scan gets the scanner again.',
                            ]}
                            step2ButtonText="Delete scanner data" loading={busy === 'delete-data'}
                            onsubmit={async () => { await post('delete-data'); return true; }} />
                    {/if}
                    {#key scanning.enabled}
                        <div>
                            <ModalConfirmation title={scanning.enabled ? 'Disable image scanning?' : 'Enable image scanning?'}
                                buttonTitle={scanning.enabled ? 'Disable' : 'Enable'}
                                warningMessage={scanning.enabled
                                    ? 'New deployments and running images on this server are no longer checked for vulnerabilities. You can enable it again at any time.'
                                    : 'Scans run on this server and use its resources. You can disable it again at any time.'}
                                temporaryDisableTwoStepConfirmation confirmWithText={false} confirmWithPassword={false}
                                actions={scanning.enabled
                                    ? ['Coolify stops scanning the images and the operating system packages of this server.', 'Scan results and scanner data on the server stay.']
                                    : [costText]}
                                step2ButtonText={scanning.enabled ? 'Disable image scanning' : 'Enable image scanning'}
                                isHighlightedButton={!scanning.enabled} loading={busy === 'enable' || busy === 'disable'}
                                onsubmit={async () => { await post(scanning.enabled ? 'disable' : 'enable'); return true; }} />
                        </div>
                    {/key}
                {/if}
            {/snippet}
            {#if !scanning.enabled}
                <Empty size="sm" iconName="shield-alert" title={`Image scanning is off for ${serverLayout.name}.`} description={costText}
                    children={scanning.canUpdate ? undefined : askAdmin} />
            {:else if scanning.prepareState !== 'ready'}
                <div class="divide-y divide-neutral-200 rounded-lg border border-neutral-200 dark:divide-white/[0.08] dark:border-white/[0.08]">
                    <CheckpointItem title="Get scanner" icon="download" status={pullState} description={pullDescription} />
                    <CheckpointItem title="Update database" icon="database" status={databaseState} description={databaseDescription} />
                </div>
            {/if}
            <div class={[(!scanning.enabled || scanning.prepareState !== 'ready') && 'mt-5 border-t border-neutral-200 pt-5 dark:border-white/[0.07]']}>
                <SettingsSubsection id="image-rescan-section" title="Rescans"
                    helper="A rescan checks the images that run on this server again with the newest vulnerability database, between 02:00 and 05:00 server time. It finds vulnerabilities that became known after the deployment. Coolify does not run the scanner again for an image when the image and the database did not change. A failed rescan runs again the next day."
                    first>
                    <div class="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
                        <Listbox id="rescanDays" label="Rescan frequency" bind:value={limits.rescanDays} onchange={saveLimit('rescanDays')}
                            disabled={!scanning.canUpdate} error={limitErrors.rescanDays}
                            helper="With Never, Coolify scans images only at deployments and when you start a scan. Results get old, and you get no alerts for new vulnerabilities in images that run. The operating system packages are scanned only after a package update."
                            options={scanning.rescanOptions} />
                    </div>
                </SettingsSubsection>
                <SettingsSubsection id="image-scan-limits-section" title="Scanner limits"
                    helper="Limits of each scanner step on this server. Raise one when a scan stops because it took too long or ran out of memory. A new limit applies to the next scan.">
                    <div class="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
                        <Listbox id="scannerSyftTimeout" label="Syft time limit" bind:value={limits.scannerSyftTimeout} onchange={saveLimit('scannerSyftTimeout')}
                            disabled={!scanning.canUpdate} error={limitErrors.scannerSyftTimeout}
                            helper="Time to export one local image from Docker, and time to list its packages. Large images and slow disks need more time."
                            options={scanning.timeoutOptions} />
                        <Listbox id="scannerGrypeTimeout" label="Grype time limit" bind:value={limits.scannerGrypeTimeout} onchange={saveLimit('scannerGrypeTimeout')}
                            disabled={!scanning.canUpdate} error={limitErrors.scannerGrypeTimeout}
                            helper="Time to check the vulnerability database, and time to match the packages of one image with it. Slow disks need more time."
                            options={scanning.timeoutOptions} />
                        <Listbox id="scannerCpus" label="Scanner CPU limit" bind:value={limits.scannerCpus} onchange={saveLimit('scannerCpus')}
                            disabled={!scanning.canUpdate} error={limitErrors.scannerCpus}
                            helper="CPUs that each scanner step can use. Values above the CPU count of this server are not listed."
                            options={scanning.cpuOptions} />
                        <Listbox id="scannerMemoryMb" label="Scanner memory limit" bind:value={limits.scannerMemoryMb} onchange={saveLimit('scannerMemoryMb')}
                            disabled={!scanning.canUpdate} error={limitErrors.scannerMemoryMb}
                            helper="Memory that each scanner step can use. Values above the memory of this server are not listed. The server must also have this much free memory when a scan runs."
                            options={scanning.memoryOptions} />
                    </div>
                </SettingsSubsection>
                <div class="mt-5 border-t border-neutral-200 pt-5 dark:border-white/[0.07]">
                    {#key scanSettings.scopeUuid}
                        <ScanSettings scopeType="server" scopeUuid={scanSettings.scopeUuid} embedded initial={scanSettings.initial} />
                    {/key}
                </div>
            </div>
        </SettingsSection>

        {#key serverLayout.uuid}
            <HostVulnerabilities initial={host} serverUuid={serverLayout.uuid} serverName={serverLayout.name} activityUrl={serverLayout.urls.activity}
                urls={{ host: urls.host, reboot: urls.reboot, removeUnused: urls.removeUnused }} />
        {/key}
    </div>
</ServerLayout>
