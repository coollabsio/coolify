<script lang="ts">
    // livewire/server/security/patches.blade.php (Livewire\Server\Security\Patches). The package list of the last
    // check is searched, selected, and paged in the browser. While a check runs, the state reloads every 10 seconds
    // (wire:poll.10s="loadResult") and on ServerPatchCheckFinished. Updates open the process dialog with the log.
    import { page, router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import ActivityLog from '@/components/server/ActivityLog.svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import { listenTeamEvent, requestJson } from '@/components/server/api';
    import { livePoll } from '@/lib/livePoll';
    import type { ServerLayoutData } from '@/components/server/types';
    import AppLink from '@/components/ui/AppLink.svelte';
    import ExperimentalBadge from '@/components/ui/ExperimentalBadge.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Helper from '@/components/ui/Helper.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import ProcessDialog from '@/components/ui/ProcessDialog.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SplitAction from '@/components/ui/SplitAction.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import TableSearch from '@/components/ui/table/Search.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { toast, type ToastType } from '@/lib/toast';

    type PackageUpdate = { package: string; architecture: string; newVersion: string; currentVersion: string | null; security: boolean; risk: string | null };
    type HeldUpdate = { package: string; architecture: string; newVersion: string; currentVersion: string; heldReason: string | null };
    /** ServerSecurityPatchesController::patchState(). */
    type PatchState = {
        checking: boolean;
        error: string | null;
        checkedAt: { human: string; exact: string } | null;
        updates: PackageUpdate[];
        heldUpdates: HeldUpdate[];
        packageManager: string | null;
        securityUpdates: number | null;
        rebootRequired: boolean;
        newerRelease: string | null;
        fullUpgradeOnly: boolean;
        autoUpdatesSupported: boolean;
        removeUnusedSupported: boolean;
        autoSecurityUpdates: boolean;
        /** The last automatic update run, while automatic updates are on. */
        lastAutoRun: { startedAt: string; failed: boolean; packages: number } | null;
    };
    type PatchForm = { patchCheckFrequency: string; autoSecurityUpdatesTime: string };
    type JsonToast = { type: ToastType; title: string; description?: string };

    let { serverLayout, functional, serverName, canUpdate, isDev, patch: serverPatch, form: serverForm, riskLabels, heldReasonLabels, urls }: {
        serverLayout: ServerLayoutData;
        functional: boolean;
        serverName: string;
        canUpdate: boolean;
        isDev: boolean;
        patch: PatchState;
        form: PatchForm;
        riskLabels: Record<string, string>;
        heldReasonLabels: Record<string, string>;
        urls: {
            save: string; state: string; check: string; autoUpdates: string; autoUpdatesLog: string; update: string;
            removeUnused: string; reboot: string; testEmail: string; notifications: string;
        };
    } = $props();

    /** Package names are short, so a longer search can match nothing (Patches::SEARCH_MAX_LENGTH). */
    const SEARCH_MAX_LENGTH = 100;

    let patch = $state<PatchState>(untrack(() => serverPatch));
    // svelte-ignore state_referenced_locally
    let form = $state<PatchForm>({ ...serverForm });
    // svelte-ignore state_referenced_locally
    let snapshot = $state<PatchForm>({ ...serverForm });
    let saving = $state(false);
    let search = $state('');
    let searchInput = $state('');
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    let perPage = $state(10);
    let currentPage = $state(1);
    let selectedPackages = $state<string[]>([]);
    let menuOpen = $state(false);
    let removeUnusedOpen = $state(false);
    let rebootOpen = $state(false);
    let logsOpen = $state(false);
    let activityUrl = $state<string | null>(null);
    let checkStarting = $state(false);

    $effect.pre(() => {
        const nextPatch = serverPatch;
        const nextForm = serverForm;
        untrack(() => {
            patch = nextPatch;
            form = { ...nextForm };
            snapshot = { ...nextForm };
        });
    });

    // loadResult(): the selection keeps only packages of the last check.
    $effect(() => {
        const packages = new Set(patch.updates.map((update) => update.package));
        untrack(() => {
            if (selectedPackages.some((name) => !packages.has(name))) {
                selectedPackages = selectedPackages.filter((name) => packages.has(name));
            }
        });
    });

    const teamId = $derived((page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id);
    const formDirty = $derived(form.patchCheckFrequency !== snapshot.patchCheckFrequency || form.autoSecurityUpdatesTime !== snapshot.autoSecurityUpdatesTime);
    const totalUpdates = $derived(patch.updates.length);
    const securityUpdates = $derived(patch.securityUpdates);
    const riskyUpdates = $derived(patch.updates.filter((update) => update.risk !== null).length);
    const plural = (word: string, count: number | null): string => (count === 1 ? word : `${word}s`);
    const matching = $derived.by(() => {
        const term = search.trim().toLowerCase();
        return term === '' ? patch.updates : patch.updates.filter((update) => update.package.toLowerCase().includes(term));
    });
    const lastPage = $derived(Math.max(1, Math.ceil(matching.length / perPage)));
    const pageNumber = $derived(Math.max(1, Math.min(currentPage, lastPage)));
    const shown = $derived(matching.slice((pageNumber - 1) * perPage, pageNumber * perPage));
    const allMatchingSelected = $derived(matching.length > 0 && matching.every((update) => selectedPackages.includes(update.package)));
    const canSelect = $derived(!patch.fullUpgradeOnly && canUpdate);
    const selectedRisky = $derived(patch.updates.filter((update) => selectedPackages.includes(update.package) && update.risk !== null).length);
    const autoUpdatesHelper = $derived(
        `${patch.packageManager === 'apt' ? 'Uses unattended-upgrades for the security origins only.' : 'Uses dnf-automatic with upgrade_type = security.'} Turning it off removes the Coolify configuration and keeps the operating system default.`,
    );

    async function reloadState(): Promise<void> {
        const body = await requestJson<{ patch: PatchState }>(urls.state, { method: 'POST' });
        if (body) {
            patch = body.patch;
        }
    }

    // wire:poll.10s="loadResult" while the check runs. The check ends with ServerPatchCheckFinished, which the
    // listener below handles also while no check runs, so the poll subscribes no event of its own. A package update
    // (ServerPackagesUpdateFinished, not broadcast) starts a new check, which ends with the same event.
    $effect(() => {
        if (!patch.checking) {
            return;
        }
        return untrack(() => livePoll({ refresh: reloadState, interval: 10_000 }));
    });

    $effect(() => listenTeamEvent(teamId, 'ServerPatchCheckFinished', (payload) => {
        if (payload.serverUuid === undefined || payload.serverUuid === null || payload.serverUuid === serverLayout.uuid) {
            reloadState();
        }
    }));

    function save(): void {
        snapshot = { ...form };
        saving = true;
        router.post(urls.save, { ...form }, { preserveScroll: true, preserveState: true, onFinish: () => (saving = false) });
    }

    function onSearchInput(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => {
            search = searchInput.slice(0, SEARCH_MAX_LENGTH);
            currentPage = 1;
        }, 300);
    }

    function toggleAllPackages(): void {
        const names = matching.map((update) => update.package);
        selectedPackages = names.every((name) => selectedPackages.includes(name))
            ? selectedPackages.filter((name) => !names.includes(name))
            : [...new Set([...selectedPackages, ...names])];
    }

    function togglePackage(name: string, checked: boolean): void {
        selectedPackages = checked ? [...selectedPackages, name] : selectedPackages.filter((item) => item !== name);
    }

    async function checkForUpdates(): Promise<void> {
        checkStarting = true;
        const body = await requestJson<{ patch: PatchState }>(urls.check, { method: 'POST' });
        checkStarting = false;
        if (body) {
            patch = body.patch;
        }
    }

    /** An action that starts a remote process answers {activityId}, or {toast} when it did not start. */
    async function startProcess(url: string, data: Record<string, unknown> = {}): Promise<boolean> {
        const body = await requestJson<{ activityId?: number; toast?: JsonToast }>(url, { method: 'POST', data });
        if (body?.toast) {
            toast(body.toast.type, body.toast.title, body.toast.description ?? '');
        }
        if (body?.activityId !== undefined) {
            activityUrl = `${serverLayout.urls.activity}/${body.activityId}`;
            logsOpen = true;
            return true;
        }
        return false;
    }

    /** Livewire loadAutomaticUpdatesLog() ("Show update log"). */
    let automaticUpdatesLog = $state<string | null>(null);
    let loadingLog = $state(false);
    async function loadAutomaticUpdatesLog(): Promise<void> {
        loadingLog = true;
        try {
            const body = await requestJson<{ log?: string; toast?: JsonToast }>(urls.autoUpdatesLog, { method: 'POST' });
            if (body?.toast) {
                toast(body.toast.type, body.toast.title, body.toast.description ?? '');
            }
            if (body?.log !== undefined) {
                automaticUpdatesLog = body.log;
            }
        } finally {
            loadingLog = false;
        }
    }

    async function postWithToast(url: string, data: Record<string, unknown> = {}): Promise<void> {
        const body = await requestJson<{ toast?: JsonToast }>(url, { method: 'POST', data });
        if (body?.toast) {
            toast(body.toast.type, body.toast.title, body.toast.description ?? '');
        }
    }

    async function updateSelected(): Promise<true> {
        if (await startProcess(urls.update, { packages: selectedPackages })) {
            selectedPackages = [];
        }
        return true;
    }

    async function toggleAutomaticSecurityUpdates(): Promise<true> {
        await postWithToast(urls.autoUpdates, { autoSecurityUpdatesTime: form.autoSecurityUpdatesTime });
        router.reload({ only: ['patch', 'form'] });
        return true;
    }
</script>

<ServerLayout {serverLayout} activeMenu="security" activeSubMenu="patches">
    <ProcessDialog title="Package Update Logs" closeWithX size="xl" bind:open={logsOpen} onclose={() => (activityUrl = null)}>
        {#snippet content()}
            <div class="flex h-full min-h-0 flex-col">
                <ActivityLog url={activityUrl} fullHeight />
            </div>
        {/snippet}
    </ProcessDialog>

    <div class="application-settings-form flex w-full min-w-0 flex-col gap-6">
        {#if !functional}
            <Empty size="sm" iconName="shield-alert" title={`Coolify cannot reach ${serverName}.`}
                description="Patching runs commands on the server. Validate the server first." />
        {:else}
            <form onsubmit={(event) => { event.preventDefault(); save(); }}>
                <UnsavedBar dirty={formDirty} {saving} onsave={save} />

                <SettingsSection id="server-patching-overview-section" title="Server patching"
                    helper="Discover and apply operating system package updates.">
                    {#snippet badges()}
                        {#if patch.checking}
                            <StatusBadge status="Checking…" type="neutral" spinning />
                        {:else if patch.error}
                            <StatusBadge status="Check failed" type="error" />
                        {:else if patch.checkedAt}
                            {#if totalUpdates === 0}
                                <StatusBadge status="Up to date" type="success" />
                            {:else if (securityUpdates ?? 0) > 0}
                                <StatusBadge status={`${securityUpdates} ${plural('security update', securityUpdates)}`} type="error" />
                            {:else}
                                <StatusBadge status={`${totalUpdates} ${plural('update', totalUpdates)}`} type="warning" />
                            {/if}
                            {#if patch.rebootRequired}
                                <StatusBadge status="Reboot required" type="warning" />
                            {/if}
                        {:else}
                            <StatusBadge status="Not checked yet" type="neutral" />
                        {/if}
                    {/snippet}
                    {#snippet actions()}
                        <ExperimentalBadge />
                        {#if canUpdate}
                            <SplitAction id="server-patching-actions" anchored bind:open={menuOpen}
                                mainProps={{ onclick: () => (menuOpen = !menuOpen), 'aria-haspopup': 'menu' }}>
                                {#snippet main()}
                                    Actions
                                {/snippet}
                                {#snippet children(close)}
                                    <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                                        onclick={() => { close(); checkForUpdates(); }} disabled={patch.checking || checkStarting}>
                                        <Reicon name="refresh" class="size-3.5 opacity-70" />
                                        Check for updates
                                    </button>
                                    {#if patch.removeUnusedSupported}
                                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                                            onclick={() => { close(); removeUnusedOpen = true; }}>
                                            <Reicon name="trash" class="size-3.5 opacity-70" />
                                            Remove unused packages
                                        </button>
                                    {/if}
                                    {#if patch.rebootRequired}
                                        <button type="button" class="listbox-option justify-start! gap-2.5! text-red-500!" role="menuitem"
                                            onclick={() => { close(); rebootOpen = true; }}>
                                            <Reicon name="restart" class="size-3.5 opacity-70" />
                                            Reboot server
                                        </button>
                                    {/if}
                                    {#if isDev}
                                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                                            onclick={() => { close(); postWithToast(urls.testEmail); }}>
                                            <Reicon name="mail" class="size-3.5 opacity-70" />
                                            Send test email
                                        </button>
                                    {/if}
                                {/snippet}
                            </SplitAction>
                            <div class="hidden" aria-hidden="true">
                                {#if patch.removeUnusedSupported}
                                    <ModalConfirmation title="Remove unused packages?" buttonTitle="Remove unused packages" bind:open={removeUnusedOpen}
                                        actions={[
                                            'Removes packages that nothing needs anymore, and old kernels.',
                                            'The running kernel and the newest kernel stay installed.',
                                        ]}
                                        warningMessage="Coolify cannot restore removed packages. Check the logs when it is done."
                                        confirmWithText={false} confirmWithPassword={false} step2ButtonText="Remove"
                                        onsubmit={async () => { await startProcess(urls.removeUnused); return true; }}>
                                        {#snippet trigger()}
                                            <button id="server-patching-remove-unused-trigger" type="button">Remove unused packages</button>
                                        {/snippet}
                                    </ModalConfirmation>
                                {/if}
                                {#if patch.rebootRequired}
                                    <ModalConfirmation title="Reboot server?" buttonTitle="Reboot server" bind:open={rebootOpen}
                                        warningMessage="The containers on this server stop until the server is back."
                                        actions={[
                                            'The server reboots in a few seconds.',
                                            'All containers on this server stop, and the containers with a restart policy start again after the reboot.',
                                            'The server is not reachable for a few minutes.',
                                        ]}
                                        confirmationText={serverName} confirmationLabel="Enter the server name to confirm"
                                        shortConfirmationLabel="Server name" confirmWithPassword={false} step2ButtonText="Reboot server"
                                        onsubmit={async () => { await postWithToast(urls.reboot); return true; }}>
                                        {#snippet trigger()}
                                            <button id="server-patching-reboot-trigger" type="button">Reboot server</button>
                                        {/snippet}
                                    </ModalConfirmation>
                                {/if}
                            </div>
                        {/if}
                    {/snippet}

                    <div class="flex flex-col gap-4">
                        <div class="flex flex-wrap items-center gap-2 text-sm text-neutral-600 dark:text-fg-dim">
                            <span>
                                Last checked:
                                {#if patch.checkedAt}
                                    <span title={patch.checkedAt.exact}>{patch.checkedAt.human}</span>
                                {:else}
                                    never
                                {/if}
                            </span>
                        </div>

                        {#if patch.newerRelease}
                            <Callout type="info" title={`Amazon Linux ${patch.newerRelease} is available`}>
                                Amazon Linux keeps the server on its installed release, so the updates on this page and the
                                automatic security updates come only from that release. Newer fixes come with a new
                                release. To upgrade, run <code>dnf upgrade --releasever={patch.newerRelease}</code> on the
                                server, after you read the
                                <a class="underline" target="_blank" rel="noopener noreferrer"
                                    href={`https://docs.aws.amazon.com/linux/al2023/release-notes/relnotes-${patch.newerRelease}.html`}>release notes</a>.
                            </Callout>
                        {/if}

                        <div class={['grid gap-4', patch.autoUpdatesSupported && 'lg:grid-cols-3']}>
                            <Input id="patchCheckFrequency" label="Check frequency" placeholder="weekly (default, on Sunday)" disabled={!canUpdate}
                                helper="Cron expression or preset such as daily, weekly, or monthly. Leave empty for the default: weekly, at a fixed time on Sunday. Coolify notifies your team when updates are available and when a check starts to fail."
                                bind:value={form.patchCheckFrequency} dirty={form.patchCheckFrequency !== snapshot.patchCheckFrequency} />
                            {#if patch.autoUpdatesSupported}
                                <div class="w-full">
                                    <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
                                        <!-- svelte-ignore a11y_label_has_associated_control -->
                                        <label class="mb-0! flex items-center gap-1 text-sm font-medium leading-4">Automatic security updates</label>
                                        <Helper helper={autoUpdatesHelper} />
                                    </div>
                                    <div class="input flex items-center justify-between gap-2 pr-1!">
                                        <span class="flex min-w-0 items-center gap-2 truncate text-neutral-700 dark:text-fg-dim">
                                            <span class={['size-1.5 shrink-0 rounded-full', patch.autoSecurityUpdates ? 'bg-emerald-500' : 'bg-neutral-400 dark:bg-neutral-500']}></span>
                                            {patch.autoSecurityUpdates ? 'On, every day' : 'Off'}
                                        </span>
                                        {#if canUpdate}
                                            {#key patch.autoSecurityUpdates}
                                                <div class="flex shrink-0">
                                                    {#if patch.autoSecurityUpdates}
                                                        <ModalConfirmation title="Turn off automatic security updates?"
                                                            warningMessage="Security fixes are then not installed automatically by Coolify."
                                                            temporaryDisableTwoStepConfirmation confirmWithText={false} confirmWithPassword={false}
                                                            actions={[
                                                                'Coolify removes its configuration from the server.',
                                                                'The server uses the default of the operating system again. Check it if you want no automatic updates at all.',
                                                            ]}
                                                            step2ButtonText="Turn off" onsubmit={toggleAutomaticSecurityUpdates}>
                                                            {#snippet trigger()}
                                                                <button type="button"
                                                                    class="h-6 shrink-0 rounded-md border border-neutral-200 bg-white px-2 text-[12px] font-medium text-neutral-800 hover:bg-neutral-50 dark:border-white/[0.1] dark:bg-white/[0.06] dark:text-fg dark:hover:bg-white/[0.1]">
                                                                    Turn off
                                                                </button>
                                                            {/snippet}
                                                        </ModalConfirmation>
                                                    {:else}
                                                        <ModalConfirmation title="Turn on automatic security updates?"
                                                            warningMessage="Updates run without you. Your resources can stop for a short time during an update. You can turn this off at any time."
                                                            temporaryDisableTwoStepConfirmation confirmWithText={false} confirmWithPassword={false}
                                                            actions={[
                                                                'Every day at the time in Maintenance window (time zone of the server), the server installs security updates without asking.',
                                                                'If Docker comes from the operating system packages (for example docker.io or moby-engine), a security update of Docker restarts it, and all containers on this server stop and start again. Docker from the Docker repository (docker-ce, as Coolify installs it) has no security updates there and is not updated.',
                                                                'Services that use an updated library (for example OpenSSL or glibc) can restart.',
                                                                'A new kernel is installed, but the server is not rebooted. Coolify then shows Reboot required.',
                                                            ]}
                                                            step2ButtonText="Turn on" onsubmit={toggleAutomaticSecurityUpdates}>
                                                            {#snippet trigger()}
                                                                <!-- The Blade trigger has a bare isHighlighted attribute. -->
                                                                <button type="button" {...{ ishighlighted: '' }} class="h-6 shrink-0 rounded-md border px-2 text-[12px] font-medium">
                                                                    Turn on
                                                                </button>
                                                            {/snippet}
                                                        </ModalConfirmation>
                                                    {/if}
                                                </div>
                                            {/key}
                                        {/if}
                                    </div>
                                    {#if patch.lastAutoRun}
                                        <p class="mt-1.5 text-[12px] text-neutral-500 dark:text-fg-dim">
                                            Last run {patch.lastAutoRun.startedAt} (server time):
                                            {#if patch.lastAutoRun.failed}
                                                <span class="text-red-600 dark:text-red-400">failed</span>
                                            {:else if patch.lastAutoRun.packages > 0}
                                                {patch.lastAutoRun.packages} {plural('package', patch.lastAutoRun.packages)} updated
                                            {:else}
                                                no updates needed
                                            {/if}
                                        </p>
                                    {/if}
                                </div>
                                <Input id="autoSecurityUpdatesTime" label="Maintenance window" placeholder="03:00" disabled={!canUpdate}
                                    helper="Daily start time (24-hour HH:MM) in the time zone of the server. Updates that need a reboot are installed, but the server is not rebooted."
                                    bind:value={form.autoSecurityUpdatesTime} dirty={form.autoSecurityUpdatesTime !== snapshot.autoSecurityUpdatesTime} />
                            {/if}
                        </div>

                        {#if patch.autoUpdatesSupported}
                            <div class="flex flex-col gap-2">
                                <div class="flex items-center gap-2">
                                    <Button type="button" loading={loadingLog} onclick={loadAutomaticUpdatesLog}>
                                        {automaticUpdatesLog === null ? 'Show update log' : 'Reload update log'}
                                    </Button>
                                    <Helper helper="Shows the last and the next run of the automatic updates, and the log of the last runs on the server. Use it to check that security updates are installed." />
                                </div>
                                {#if automaticUpdatesLog !== null}
                                    <pre class="max-h-96 overflow-auto rounded-lg bg-white p-4 font-mono text-xs leading-5 text-neutral-700 ring-1 ring-neutral-200 dark:bg-neutral-950 dark:text-neutral-300 dark:ring-white/[0.08]">{automaticUpdatesLog}</pre>
                                {/if}
                            </div>
                        {/if}

                        <Callout type="info" title="Supported package managers">
                            Automated package discovery currently supports apk, apt, dnf, pacman, and zypper. Automatic
                            security updates are available for apt and dnf (Debian, Ubuntu, and RHEL family){#if patch.packageManager && !patch.autoUpdatesSupported}; this server uses {patch.packageManager}{/if}.
                            Status notifications can be managed from
                            <AppLink class="font-medium underline" href={urls.notifications}>notification settings</AppLink>.
                        </Callout>
                    </div>
                </SettingsSection>
            </form>

            {#if patch.checking}
                <div>
                    <SettingsSection title="Checking for updates" helper="Package discovery runs in the background and can take several minutes.">
                        <div class="flex items-center gap-3 py-4 text-sm text-neutral-600 dark:text-fg-dim">
                            <Loading />
                            Inspecting installed packages…
                        </div>
                    </SettingsSection>
                </div>
            {:else if patch.error}
                <SettingsSection id="server-package-updates-section" title="Package updates" helper="Available operating system updates for this server.">
                    <Callout type="danger" title="Could not check for updates">
                        {patch.error}
                    </Callout>
                </SettingsSection>
            {:else if patch.checkedAt && totalUpdates === 0}
                <SettingsSection id="server-package-updates-section" title="Package updates" helper="Available operating system updates for this server.">
                    {#snippet badges()}
                        <StatusBadge status="Up to date" type="success" />
                    {/snippet}
                    <Empty size="sm" title="Server is up to date" description="No package updates are currently available." iconName="check-circle" />
                </SettingsSection>
            {:else if totalUpdates > 0}
                <SettingsSection id="server-package-updates-section" title="Package updates"
                    helper={`${totalUpdates} ${plural('update', totalUpdates)} available${securityUpdates !== null ? `, ${securityUpdates} of them security ${plural('update', securityUpdates)}` : ''}.`}
                    flush>
                    {#snippet badges()}
                        <StatusBadge status={`${totalUpdates} ${plural('update', totalUpdates)}`} type={(securityUpdates ?? 0) > 0 ? 'error' : 'warning'} />
                    {/snippet}
                    {#snippet actions()}
                        <div class="w-56">
                            <TableSearch placeholder="Search packages" maxlength={SEARCH_MAX_LENGTH} bind:value={searchInput} oninput={onSearchInput} />
                        </div>
                        {#if canUpdate}
                            {#if selectedPackages.length > 0}
                                <Button onclick={() => (selectedPackages = [])}>Clear selection</Button>
                                {#key selectedPackages.join(',')}
                                    <div>
                                        <ModalConfirmation title="Update selected packages?"
                                            buttonTitle={`Update ${selectedPackages.length} selected`} isHighlightedButton
                                            actions={[
                                                `Coolify updates ${selectedPackages.join(', ')}.`,
                                                selectedRisky > 0
                                                    ? `${selectedRisky} of them can restart Docker, the running containers, or core system services, or need a reboot.`
                                                    : 'Some services on the server can restart.',
                                            ]}
                                            warningMessage="Coolify cannot roll back a package update. Check the update logs when it is done."
                                            confirmWithText={false} confirmWithPassword={false} step2ButtonText="Update"
                                            onsubmit={updateSelected} />
                                    </div>
                                {/key}
                            {:else}
                                <ModalConfirmation title="Confirm package update?" buttonTitle="Update all packages" isHighlightedButton
                                    actions={[
                                        'All packages will be updated to their latest available versions.',
                                        riskyUpdates > 0
                                            ? `${riskyUpdates} ${plural('update', riskyUpdates)} can restart Docker, the running containers, or core system services, or need a reboot.`
                                            : 'Some services on the server can restart.',
                                    ]}
                                    confirmationText="Update All Packages" confirmationLabel="Confirm by entering the text below"
                                    shortConfirmationLabel="Confirmation" confirmWithPassword={false} step2ButtonText="Update All Packages"
                                    onsubmit={async () => { await startProcess(urls.update, { all: true }); return true; }} />
                            {/if}
                        {/if}
                    {/snippet}

                    {#if patch.fullUpgradeOnly}
                        <div class="px-4 pt-4">
                            <Callout type="info" title="Full system upgrade only">
                                Arch Linux does not support partial upgrades, so packages cannot be updated one by one.
                            </Callout>
                        </div>
                    {/if}

                    {#if shown.length === 0}
                        <div class="p-6">
                            <Empty size="sm" title="No matching updates" description="Try another package name, or clear the search." iconName="search" />
                        </div>
                    {:else}
                        <div class="data-table">
                            <div class="data-table-header package-updates-table-grid">
                                <span class="flex items-center">
                                    {#if canSelect}
                                        <input type="checkbox" onclick={toggleAllPackages} checked={allMatchingSelected}
                                            aria-label="Select all packages"
                                            class="size-4 cursor-pointer rounded-sm border-neutral-300 text-accent focus:ring-accent dark:border-white/20 dark:bg-transparent" />
                                    {/if}
                                </span>
                                <span>Package</span>
                                <span>New version</span>
                            </div>
                            {#each shown as update (`${update.package}-${update.architecture}`)}
                                <div class="data-table-row package-updates-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                                    <div class="flex items-center">
                                        {#if canSelect}
                                            <input type="checkbox" value={update.package} checked={selectedPackages.includes(update.package)}
                                                onchange={(event) => togglePackage(update.package, event.currentTarget.checked)}
                                                id={`select-package-${update.package}`} aria-label={`Select ${update.package}`}
                                                class="size-4 cursor-pointer rounded-sm border-neutral-300 text-accent focus:ring-accent dark:border-white/20 dark:bg-transparent" />
                                        {/if}
                                    </div>
                                    <label for={`select-package-${update.package}`} class="flex min-w-0 cursor-pointer items-center gap-2">
                                        {#if update.risk}
                                            <span class="shrink-0" data-tooltip={riskLabels[update.risk] ?? ''}>
                                                <Reicon name="alert-triangle" class="text-red-500" />
                                                <span class="sr-only">{riskLabels[update.risk] ?? ''}</span>
                                            </span>
                                        {/if}
                                        <span class="min-w-0 truncate font-mono text-[12px] text-neutral-950 dark:text-fg">
                                            {update.package}
                                        </span>
                                        {#if update.security}
                                            <StatusBadge status="Security" type="error" />
                                        {/if}
                                    </label>
                                    <div class="min-w-0">
                                        <p class="truncate font-mono text-[12px] text-neutral-700 dark:text-fg-dim">
                                            {update.newVersion}
                                        </p>
                                        {#if update.currentVersion && update.currentVersion !== 'unknown'}
                                            <p class="mt-0.5 truncate text-[10px] text-neutral-500 dark:text-fg-faint">
                                                Current: {update.currentVersion}
                                            </p>
                                        {/if}
                                    </div>
                                </div>
                            {/each}
                            <TablePagination from={(pageNumber - 1) * perPage + 1} to={Math.min(matching.length, pageNumber * perPage)}
                                total={matching.length} currentPage={pageNumber} {lastPage}
                                onprevious={() => (currentPage = pageNumber - 1)} onnext={() => (currentPage = pageNumber + 1)}>
                                {#snippet pageSize()}
                                    <PageSizeSelect storageKey="coolify.page-size.server-package-updates" selected={perPage}
                                        onapply={(size) => { perPage = Math.max(1, Math.min(100, size)); currentPage = 1; }} />
                                {/snippet}
                            </TablePagination>
                        </div>
                    {/if}
                </SettingsSection>
            {/if}

            {#if !patch.checking && !patch.error && patch.heldUpdates.length > 0}
                <SettingsSection id="server-held-updates-section" title="Held back updates"
                    helper="The package manager does not install these updates. Phased rollout: Ubuntu releases the update to a part of all servers at a time, and this server gets it in a later phase. Held: a package hold (apt-mark hold) or a version pin (/etc/apk/world) on the server blocks the update."
                    flush>
                    {#snippet badges()}
                        <StatusBadge status={`${patch.heldUpdates.length} held`} type="warning" />
                    {/snippet}
                    <div class="data-table">
                        <div class="data-table-header held-updates-table-grid">
                            <span>Package</span>
                            <span>New version</span>
                            <span class="text-right">Reason</span>
                        </div>
                        {#each patch.heldUpdates as update (`${update.package}-${update.architecture}`)}
                            <div class="data-table-row held-updates-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                                <span class="min-w-0 truncate font-mono text-[12px] text-neutral-950 dark:text-fg">
                                    {update.package}
                                </span>
                                <div class="min-w-0">
                                    <p class="truncate font-mono text-[12px] text-neutral-700 dark:text-fg-dim">
                                        {update.newVersion}
                                    </p>
                                    <p class="mt-0.5 truncate text-[10px] text-neutral-500 dark:text-fg-faint">
                                        Current: {update.currentVersion}
                                    </p>
                                </div>
                                <div class="flex justify-end">
                                    <StatusBadge status={heldReasonLabels[update.heldReason ?? ''] ?? 'Held'} type="warning" />
                                </div>
                            </div>
                        {/each}
                    </div>
                </SettingsSection>
            {/if}
        {/if}
    </div>
</ServerLayout>
