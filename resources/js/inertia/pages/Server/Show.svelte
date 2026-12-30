<script lang="ts" module>
    /** UpdateServerGeneralSettings::values(): the fields of the form (the Livewire properties of Livewire\Server\Show). */
    export type ServerGeneralForm = {
        name: string;
        description: string | null;
        ip: string;
        user: string;
        port: string | number;
        connectionTimeout: string | number;
        serverTimezone: string;
        wildcardDomain: string | null;
        publicIpv4: string | null;
        publicIpv6: string | null;
    };

    export type ServerShowServer = {
        uuid: string;
        name: string;
        isLocalhost: boolean;
        isFunctional: boolean;
        isTransferredAway: boolean;
        canRestoreIp: boolean;
        canBeValidated: boolean;
        teamId: number;
        forceDisabledCloud: boolean;
        canBeReEnabled: boolean;
        hostKeyPending: boolean;
        hasMetadata: boolean;
        details: { label: string; value: string }[] | null;
        gpus: { list: { index: number | string | null; name: string; memoryGb: number; uuid: string }[] | null } | null;
        nvidiaContainerToolkit: boolean;
        validationLogs: HtmlSegment[] | null;
        transfer: { target: string; transferredAt: string } | null;
        provider: { name: string; key: string; status: string | null; hasToken: boolean; refreshOnLoad: boolean } | null;
        limaStartCommand: string | null;
    };
</script>

<script lang="ts">
    // livewire/server/show.blade.php (Livewire\Server\Show): the General page of a server. Save posts the form
    // (submit()); the server role saves at once (requestServerRoleChange()); "Validate connection" opens the
    // checkpoints of Livewire\Server\ValidateAndInstall. The actions answer JSON with Livewire-style toasts.
    import { anchorMenu } from '@/lib/anchorMenu';
    import { router } from '@inertiajs/svelte';
    import { onMount, untrack } from 'svelte';
    import ProviderLinkModal from '@/components/server/ProviderLinkModal.svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import TransferFinish from '@/components/server/TransferFinish.svelte';
    import ValidateAndInstall from '@/components/server/ValidateAndInstall.svelte';
    import HtmlSegments, { type HtmlSegment } from '@/components/ui/HtmlSegments.svelte';
    import { listenTeamEvent } from '@/components/server/api';
    import { requestJson } from '@/lib/http';
    import { showToasts, type ServerToast } from '@/lib/toast';
    import type { LinkableProvider, ServerLayoutData } from '@/components/server/types';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ProcessDialog from '@/components/ui/ProcessDialog.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { clickOutside, visit } from '@/lib/shell.svelte';
    import { formState } from '@/lib/formState.svelte';
    import { onPropReload } from '@/lib/propReload';

    type Urls = {
        save: string;
        role: string;
        validate: string;
        validationStep: string;
        checkLocalhost: string;
        metadata: string;
        providerStatus: string;
        powerOn: string;
        providerSearch: string;
        providerLink: string;
        enableManagement: string;
        security: string;
        transfer: string;
        transferFinishRefresh: string;
        activity: string;
    };

    let {
        serverLayout,
        canUpdate,
        form: serverForm,
        serverRole,
        isSwarmWorker,
        isValidating,
        dockerMinimumVersion,
        timezones,
        server,
        linkableProviders,
        urls,
        transferFinish = null,
    }: {
        serverLayout: ServerLayoutData;
        canUpdate: boolean;
        form: ServerGeneralForm;
        serverRole: string;
        isSwarmWorker: boolean;
        isValidating: boolean;
        dockerMinimumVersion: string;
        timezones: string[];
        server: ServerShowServer;
        linkableProviders: LinkableProvider[];
        urls: Urls;
        transferFinish?: unknown;
    } = $props();

    // The props that an action changes on the server (Livewire refreshServerShow). The form keeps what the user typed.
    const reloadProps = ['server', 'serverLayout', 'serverRole', 'isSwarmWorker', 'isValidating', 'linkableProviders', 'transferFinish'];

    const { form, isDirty, isFormDirty, load, markSaved } = formState(() => serverForm);
    // svelte-ignore state_referenced_locally
    let role = $state<ListboxValue>(serverRole);
    let pendingRole: string | null = null;
    let roleConfirmOpen = $state(false);
    let saving = $state(false);
    let busy = $state<string | null>(null);
    // svelte-ignore state_referenced_locally
    let validationOpen = $state(isValidating && server.canBeValidated);
    let linkMenuOpen = $state(false);
    let validator = $state<ReturnType<typeof ValidateAndInstall>>();

    // Another server (the switcher keeps this page): start again with its values.
    let shownServer = untrack(() => server.uuid);
    $effect.pre(() => {
        const uuid = server.uuid;
        if (uuid !== shownServer) {
            shownServer = uuid;
            untrack(() => {
                load();
                validationOpen = isValidating && server.canBeValidated;
            });
        }
    });
    onPropReload('serverRole', () => (role = serverRole));

    const fields = Object.keys(untrack(() => serverForm)) as (keyof ServerGeneralForm)[];
    const timezoneOptions = $derived(timezones.map((timezone) => ({ value: timezone, label: timezone })));
    const roleOptions = [
        { value: 'deployment', label: 'Deployments only', description: 'Runs your resources. Images are built on a build server.' },
        { value: 'build', label: 'Builds only', description: 'The only role that builds images for other servers. Can also run GitHub Actions runners.' },
        { value: 'both', label: 'Deployments and builds', description: 'Builds and runs only the resources on this server. Not used as a build server for other servers. Can also run GitHub Actions runners.' },
    ];
    const provider = $derived(server.provider);
    const providerStatusType = $derived.by((): StatusBadgeType => {
        const status = provider?.status ?? '';
        if (['running', 'active'].includes(status)) {
            return 'success';
        }
        if (['starting', 'initializing', 'pending', 'new', 'initial', 'creating', 'unsuspending', 'recreating', 'restoring'].includes(status)) {
            return 'warning';
        }
        if (['off', 'stopped', 'suspended', 'archive', 'deleted', 'destroyed', 'error'].includes(status)) {
            return 'error';
        }
        return 'neutral';
    });
    const canRefreshProvider = $derived(!!provider && provider.hasToken && !server.isTransferredAway);
    const showPowerOn = $derived(
        !!provider && provider.hasToken && !server.isTransferredAway
            && ((provider.key === 'hetzner' && !server.isFunctional && provider.status === 'off')
                || (provider.key === 'digitalocean' && provider.status === 'off')
                || (provider.key === 'vultr' && provider.status === 'stopped')),
    );
    const showPublicIps = $derived(!isSwarmWorker && role !== 'build');

    const ucfirst = (text: string): string => text.charAt(0).toUpperCase() + text.slice(1);

    function reload(): void {
        router.reload({ only: reloadProps });
    }

    async function call<T extends { toasts?: ServerToast[] }>(name: string, url: string, data: Record<string, unknown> = {}): Promise<T | null> {
        busy = name;
        const answer = await requestJson<T>(url, { method: 'POST', data });
        busy = null;
        showToasts(answer?.toasts);
        return answer;
    }

    type SaveAnswer = { saved: boolean; form?: ServerGeneralForm; reset?: Partial<ServerGeneralForm>; toasts: ServerToast[] };

    /** Applies the answer of a form save: the saved values, or the refused fields reset to their saved values. */
    function applySave(answer: SaveAnswer | null, sent: ServerGeneralForm): void {
        if (!answer) {
            return;
        }
        if (answer.saved && answer.form) {
            // The user can type on while the request runs: keep newer edits.
            for (const field of fields) {
                if (String(form[field] ?? '') === String(sent[field] ?? '')) {
                    (form as Record<string, unknown>)[field] = answer.form[field];
                }
            }
            markSaved(answer.form);
        } else {
            markSaved(sent);
            load(answer.reset ?? {});
        }
    }

    async function save(): Promise<void> {
        const sent = { ...form };
        markSaved();
        saving = true;
        const answer = await call<SaveAnswer>('save', urls.save, { form: sent });
        saving = false;
        applySave(answer, sent);
        if (answer?.saved) {
            reload();
        }
    }

    /** Livewire requestServerRoleChange() / confirmServerRoleChange(). */
    async function changeRole(value: ListboxValue, confirmed = false): Promise<void> {
        const sent = { ...form };
        const answer = await call<SaveAnswer & { confirm?: boolean }>('role', urls.role, { role: value, confirmed, form: sent });
        if (!answer) {
            role = serverRole;
            return;
        }
        if (answer.confirm) {
            pendingRole = String(value);
            role = serverRole;
            roleConfirmOpen = true;
            return;
        }
        if (!answer.saved && !answer.form && !answer.reset) {
            // The role was refused: the listbox shows the saved role again.
            role = serverRole;
            return;
        }
        applySave(answer, sent);
        reload();
    }

    async function confirmRole(): Promise<true> {
        const value = pendingRole;
        pendingRole = null;
        if (value) {
            await changeRole(value, true);
        }
        return true;
    }

    /** Livewire validateServer(): the dialog opens at once, then the checkpoints start. */
    async function startValidation(restorePreviousIp = false): Promise<void> {
        validationOpen = true;
        const answer = await call<{ start: boolean; restoredIp?: string; toasts?: ServerToast[] }>('validate', urls.validate, { restorePreviousIp });
        if (!answer?.start) {
            validationOpen = false;
            return;
        }
        if (answer.restoredIp) {
            form.ip = answer.restoredIp;
            markSaved({ ...serverForm, ip: answer.restoredIp });
            reload();
        }
        // validateServer() dispatches init with $install (true), so the tries start at 1.
        validator?.start(1);
    }

    async function checkLocalhost(): Promise<void> {
        const sent = { ...form };
        markSaved();
        const answer = await call<SaveAnswer>('checkLocalhost', urls.checkLocalhost, { form: sent });
        applySave(answer, sent);
        reload();
    }

    async function refreshMetadata(): Promise<void> {
        await call('metadata', urls.metadata);
        reload();
    }

    async function powerOn(): Promise<void> {
        await call('powerOn', urls.powerOn);
        reload();
    }

    async function enableManagement(): Promise<true> {
        await call('enableManagement', urls.enableManagement);
        reload();
        return true;
    }

    // x-init of livewire/server/show.blade.php: refresh the cloud provider state when the page loads.
    onMount(() => {
        if (server.provider?.refreshOnLoad && !server.isTransferredAway) {
            requestJson<{ toasts: ServerToast[] }>(urls.providerStatus, { method: 'POST', data: { manual: false } }).then((answer) => {
                showToasts(answer?.toasts);
                reload();
            });
        }
    });

    // Livewire Show: echo listeners SentinelRestarted and ServerValidated, on the server team (not the session team).
    $effect(() => {
        const teamId = server.teamId;
        const uuid = server.uuid;
        const stops = [
            listenTeamEvent(teamId, 'SentinelRestarted', (payload) => {
                if (payload.serverUuid === uuid) {
                    showToasts([['success', null, 'Sentinel has been restarted successfully.']]);
                }
            }),
            listenTeamEvent(teamId, 'ServerValidated', (payload) => {
                if (payload.serverUuid && payload.serverUuid !== uuid) {
                    return;
                }
                router.reload({
                    only: reloadProps,
                    onSuccess: () => {
                        // The dialog was opened for a background validation job, which does not drive its checkpoints.
                        if (untrack(() => isValidating) === false && wasBackgroundValidation) {
                            validationOpen = false;
                            wasBackgroundValidation = false;
                        }
                    },
                });
            }),
        ];
        return () => stops.forEach((stop) => stop());
    });
    // svelte-ignore state_referenced_locally
    let wasBackgroundValidation = isValidating;
</script>

{#snippet serverOverview(localhost: boolean)}
    <div class="flex items-start gap-3">
        <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-600 dark:bg-white/[0.06] dark:text-fg-dim">
            <Reicon name="servers" class="size-4.5" />
        </div>
        <div class={localhost ? undefined : 'min-w-0'}>
            <p class={['text-sm font-medium text-neutral-950 dark:text-fg', !localhost && 'truncate']}>{localhost ? 'Localhost' : server.name}</p>
            <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                {#if !localhost && server.isTransferredAway}
                    This server was migrated away from this Coolify instance and cannot be managed here.
                {:else if server.isFunctional}
                    The server is reachable, validated, and ready to host resources.
                {:else if localhost}
                    Validate the local Docker connection before using this server.
                {:else}
                    Validate the SSH connection before using this server.
                {/if}
            </p>
        </div>
    </div>

    {#if server.details}
        <!-- livewire/server/partials/server-details.blade.php -->
        <dl class="mt-4 grid gap-x-6 gap-y-5 border-t border-neutral-200 pt-4 sm:grid-cols-2 lg:grid-cols-3 dark:border-white/[0.08]">
            {#each server.details as detail (detail.label)}
                <div>
                    <dt class="text-xs font-medium text-neutral-500 dark:text-fg-dim">{detail.label}</dt>
                    <dd class="mt-1 text-sm font-medium text-neutral-950 dark:text-fg">{detail.value}</dd>
                </div>
            {/each}
        </dl>
        {#if server.gpus}
            <div class="mt-5">
                <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">GPUs</p>
                <!-- components/server/gpu-list.blade.php -->
                <div class="text-[12px] leading-5 text-neutral-600 dark:text-fg-dim mt-2">
                    {#if server.gpus.list === null}
                        <p>Not checked yet. Refresh to find GPUs.</p>
                    {:else}
                        <ul>
                            {#each server.gpus.list as gpu (gpu.uuid)}
                                <li>
                                    <span class="font-mono font-medium text-neutral-950 dark:text-fg">{gpu.index}</span>
                                    · {gpu.name} · {gpu.memoryGb} GB ·
                                    <span class="font-mono">{gpu.uuid}</span>
                                </li>
                            {/each}
                        </ul>
                        {#if !server.nvidiaContainerToolkit}
                            <p class="mt-1 text-warning-900 dark:text-warning">
                                NVIDIA Container Toolkit not found. Containers cannot use these GPUs until you
                                <a href="https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html"
                                    class="underline" target="_blank">install it</a> and restart Docker.
                            </p>
                        {/if}
                    {/if}
                </div>
            </div>
        {/if}
    {/if}
{/snippet}

{#snippet refreshDetailsButton(disabled: boolean)}
    <Button type="button" onclick={refreshMetadata} loading={busy === 'metadata'} {disabled}
        tooltip={disabled ? 'Validate the connection first.' : null}>
        <Reicon name="refresh" class="size-3.5" />
        {server.hasMetadata ? 'Refresh details' : 'Fetch server details'}
    </Button>
{/snippet}

{#snippet forceDisabledCallout()}
    {#if server.canBeReEnabled}
        <Callout type="danger" title="Server disabled" class="mb-4">
            Coolify disabled this server because it was unreachable for more than 7 days. Coolify does not connect to it.
            Correct the connection settings, then click <strong>Validate connection</strong>. When the connection works,
            the server is enabled again.
        </Callout>
    {/if}
{/snippet}

{#snippet limaCallout()}
    {#if server.limaStartCommand}
        <Callout type="info" title="Start this Lima VM locally" class="mb-4">
            <code class="mt-2 block overflow-x-auto rounded-lg bg-neutral-950 px-3 py-2 font-mono text-[11px] text-neutral-200">{server.limaStartCommand}</code>
        </Callout>
    {/if}
{/snippet}

{#snippet validationLogs()}
    {#if server.validationLogs}
        <SettingsSection title="Previous validation output" helper="The latest output produced while checking this server.">
            <div class="max-h-72 overflow-auto rounded-lg bg-neutral-950 p-4 font-mono text-xs leading-5 text-neutral-300">
                <HtmlSegments segments={server.validationLogs} />
            </div>
        </SettingsSection>
    {/if}
{/snippet}

{#snippet connectionFields(localhost: boolean)}
    <div class="grid gap-4 sm:grid-cols-2">
        <Input id="name" label="Name" required disabled={!canUpdate || isValidating} bind:value={form.name} dirty={isDirty('name')} />
        <Input id="description" label="Description" disabled={!canUpdate || isValidating} bind:value={form.description} dirty={isDirty('description')} />
    </div>

    {#if canUpdate && server.canRestoreIp}
        <Callout type="warning" title="IP address replaced" class="mt-4">
            Coolify replaced the address after the server stopped responding. Restore the previous address or enter the current one.
            <Button type="button" disabled={isValidating || busy === 'validate' || isFormDirty()} onclick={() => startValidation(true)}>Restore previous IP and validate</Button>
        </Callout>
    {/if}
    <div class="mt-4 grid gap-4 lg:grid-cols-3">
        <Input id="ip" type="password" label="IP address or domain" helper="Enter a hostname or IP address without http:// or https://." required
            disabled={!canUpdate || isValidating || (!localhost && server.isTransferredAway)} bind:value={form.ip} dirty={isDirty('ip')} />
        <Input id="user" label="SSH user" required disabled={!canUpdate || isValidating || (!localhost && server.isTransferredAway)}
            bind:value={form.user} dirty={isDirty('user')} />
        <Input id="port" type="number" label="SSH port" required disabled={!canUpdate || isValidating || (!localhost && server.isTransferredAway)}
            bind:value={form.port} dirty={isDirty('port')} />
    </div>

    <div class="mt-4 grid gap-4 lg:grid-cols-3">
        <Input id="connectionTimeout" type="number" label="Connection timeout" helper="Seconds to wait before an SSH connection fails."
            min="1" max="300" required disabled={!canUpdate || isValidating} bind:value={form.connectionTimeout} dirty={isDirty('connectionTimeout')} />
        <Listbox id="serverTimezone" label="Server timezone" searchable
            helper={localhost ? 'Used for backup schedules, cron jobs, and displayed timestamps.' : 'Used for backups, cron jobs, and displayed timestamps.'}
            searchPlaceholder="Search timezones" searchEmptyText="No matching timezone" options={timezoneOptions}
            disabled={!canUpdate || isValidating} bind:value={form.serverTimezone as ListboxValue} />
        {#if localhost || showPublicIps}
            <Input id="wildcardDomain" label="Wildcard domain" placeholder="https://example.com"
                helper="New resources can receive generated subdomains from this domain."
                disabled={!canUpdate || isValidating} bind:value={form.wildcardDomain} dirty={isDirty('wildcardDomain')} />
        {/if}
    </div>
{/snippet}

<ServerLayout {serverLayout} activeMenu="general">
    <div class="w-full min-w-0">
        <!-- Outside the layout switch, so that the localhost server shows it too. -->
        {#if server.hostKeyPending}
            <Callout type="danger" title="The SSH host key of this server changed" class="mb-4">
                The server sent a host key that does not match the key that Coolify trusts. Check it on the
                <a href={urls.security} use:visit class="underline">Security</a> page.
            </Callout>
        {/if}

        {#if server.isLocalhost}
            <form onsubmit={(event) => { event.preventDefault(); save(); }} class="application-settings-form flex flex-col gap-6">
                <UnsavedBar dirty={isFormDirty()} {saving} onsave={save} />
                <SettingsSection id="server-overview-section" title="Server overview"
                    helper="Operating system and hardware details for the server running this Coolify instance.">
                    {#snippet actions()}
                        {@render refreshDetailsButton(!server.isFunctional)}
                        <Button type="button" onclick={checkLocalhost} loading={busy === 'checkLocalhost'} isHighlighted={!server.isFunctional}
                            authDisabled={!canUpdate} disabled={!canUpdate}>
                            <Reicon name={server.isFunctional ? 'refresh' : 'alert-circle'} class="size-3.5" />
                            {server.isFunctional ? 'Revalidate connection' : 'Validate connection'}
                        </Button>
                    {/snippet}

                    {@render forceDisabledCallout()}
                    {@render limaCallout()}
                    {@render serverOverview(true)}
                </SettingsSection>

                {@render validationLogs()}

                <SettingsSection id="server-connection-section" title="Connection" helper="Configure how Coolify identifies and connects to this server.">
                    {@render connectionFields(true)}
                </SettingsSection>
            </form>
        {:else}
            <form onsubmit={(event) => { event.preventDefault(); save(); }} class="application-settings-form flex flex-col gap-6">
                <!-- Server role saves separately; keep dirty tracking on explicit-save fields. -->
                <UnsavedBar dirty={isFormDirty()} {saving} onsave={save} />

                <SettingsSection id="server-connection-section" title="Connection" helper="Configure how Coolify identifies, reaches, and validates this server.">
                    {#snippet badges()}
                        {#if server.isTransferredAway}
                            <StatusBadge label="Transferred away" type="warning" />
                        {:else}
                            <StatusBadge label={server.isFunctional ? 'Operational' : 'Validation required'} type={server.isFunctional ? 'success' : 'warning'} />
                        {/if}
                    {/snippet}
                    {#snippet actions()}
                        {#if linkableProviders.length}
                            <div class="relative" use:clickOutside={() => (linkMenuOpen = false)}>
                                <button type="button" class="button" onclick={() => (linkMenuOpen = !linkMenuOpen)}>
                                    <Reicon name="plus" class="size-3.5" />
                                    Link provider
                                </button>
                                <!-- x-show: the menu stays in the DOM, so an open link dialog keeps its state. -->
                                <div style:display={linkMenuOpen ? undefined : 'none'}
                                    use:anchorMenu class="z-50 w-56 rounded-lg border border-neutral-200 bg-white p-1 shadow-dropdown dark:border-white/[0.1] dark:bg-raised">
                                    {#each linkableProviders as linkable (linkable.provider)}
                                        <ProviderLinkModal provider={linkable} searchUrl={urls.providerSearch} linkUrl={urls.providerLink} onlinked={reload} />
                                    {/each}
                                </div>
                            </div>
                        {/if}

                        {#if server.canBeValidated}
                            <ProcessDialog title="Validate and configure" closeWithX mobileFullscreen size="xl" bind:open={validationOpen}>
                                {#snippet content()}
                                    <ValidateAndInstall bind:this={validator} stepUrl={urls.validationStep} activityUrl={urls.activity}
                                        ask={server.isFunctional && !isValidating} {canUpdate} {dockerMinimumVersion}
                                        onclose={() => (validationOpen = false)} onvalidated={reload} />
                                {/snippet}
                                <Button type="button" isHighlighted={!server.isFunctional} loading={busy === 'validate'} onclick={() => startValidation()}>
                                    <Reicon name={server.isFunctional ? 'refresh' : 'alert-circle'} class="size-3.5" />
                                    {server.isFunctional ? 'Revalidate connection' : 'Validate connection'}
                                </Button>
                            </ProcessDialog>
                        {/if}
                        {#if server.transfer}
                            {@const transfer = server.transfer}
                            <ModalConfirmation title="Take back a transferred server?" confirmWithPassword={false} temporaryDisableTwoStepConfirmation
                                step2ButtonText="I understand, enable management" confirmationText={server.name}
                                confirmationLabel="Enter the server name to take the server back." shortConfirmationLabel="Server name"
                                actions={[
                                    'This instance starts to run deployments, webhooks, scheduled tasks, backups, proxy updates, and monitoring for this server again.',
                                    'The server records that this instance owns it. The next time the other instance connects to the server, it stops managing it automatically.',
                                    'Sentinel on the server is reconfigured to send its data to this instance.',
                                    'This instance takes back its DNS records and shows the steps that finish the take back: webhooks, DNS, Sentinel, backups, and runners.',
                                ]}
                                onsubmit={enableManagement}>
                                {#snippet warningMessage()}
                                    <strong>Changes made on {transfer.target} after {transfer.transferredAt} are lost.</strong> This instance uses its copy of the settings and resources from the time of the transfer. Use this only when {transfer.target} is lost or cannot transfer the server back. Otherwise use Transfer back, which keeps those changes.
                                {/snippet}
                                {#snippet trigger()}
                                    <Button type="button" isError authDisabled={!canUpdate} disabled={!canUpdate}>
                                        <Reicon name="alert-triangle" class="size-3.5" />
                                        Enable management
                                    </Button>
                                {/snippet}
                            </ModalConfirmation>
                        {/if}
                    {/snippet}

                    {#if server.transfer}
                        <Callout type="danger" title="Transferred to another instance" class="mb-4">
                            This server was transferred to
                            <strong>{server.transfer.target}</strong>,
                            which manages it now. Use that instance. To undo the transfer, use
                            <a href={urls.transfer} use:visit class="underline">Transfer back</a>. Keep this archive until you are sure: it is the copy
                            that an undo uses.
                        </Callout>
                    {/if}

                    <TransferFinish data={transferFinish} {canUpdate} serverUuid={server.uuid} teamId={server.teamId}
                        refreshUrl={urls.transferFinishRefresh} onchanged={reload} />

                    {@render limaCallout()}

                    {#if server.forceDisabledCloud}
                        <Callout type="danger" title="Server disabled" class="mb-4">
                            This server is disabled because the current plan server limit was exceeded.
                        </Callout>
                    {/if}

                    {@render forceDisabledCallout()}
                    {@render connectionFields(false)}

                    {#if showPublicIps}
                        <div class="mt-4 grid gap-4 lg:grid-cols-3">
                            <Input id="publicIpv4" label="Public IPv4" placeholder="203.0.113.10"
                                helper="Set this when Coolify connects to the server over a private network. DNS checks and DNS records use this address instead of the IP address above."
                                disabled={!canUpdate || isValidating} bind:value={form.publicIpv4} dirty={isDirty('publicIpv4')} />
                            <Input id="publicIpv6" label="Public IPv6" placeholder="2001:db8::10"
                                helper="Set this when Coolify connects to the server over a private network. DNS checks and DNS records use this address instead of the IP address above."
                                disabled={!canUpdate || isValidating} bind:value={form.publicIpv6} dirty={isDirty('publicIpv6')} />
                        </div>
                    {/if}

                    <div class="mt-4 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                        <Listbox id="serverRole" label="Server role" disabled={!canUpdate || isValidating}
                            helper="Builds can use large amounts of CPU and memory. Deployments on the same server can become slow or unreachable during a build. GitHub Actions runners need the Builds only or the Deployments and builds role."
                            options={roleOptions} bind:value={role} onchange={(value) => changeRole(value)} />
                    </div>
                </SettingsSection>

                <SettingsSection id="server-overview-section" title="Server overview" helper="Provider state, operating system, and hardware details.">
                    {#snippet badges()}
                        {#if provider}
                            <StatusBadge label={provider.name + (provider.status ? ' · ' + ucfirst(provider.status) : '')} type={providerStatusType} />
                        {/if}
                    {/snippet}
                    {#snippet actions()}
                        {#if showPowerOn}
                            <Button type="button" onclick={powerOn} isHighlighted loading={busy === 'powerOn'} authDisabled={!canUpdate} disabled={!canUpdate}>
                                Power On
                            </Button>
                        {/if}
                        {@render refreshDetailsButton(!server.isFunctional && !canRefreshProvider)}
                    {/snippet}

                    {@render serverOverview(false)}
                </SettingsSection>

                {@render validationLogs()}
            </form>
        {/if}
    </div>
</ServerLayout>

<ModalConfirmation title="Use this server for deployments and builds?" bind:open={roleConfirmOpen}
    confirmWithText={false} confirmWithPassword={false} step2ButtonText="Enable deployments and builds"
    warningMessage="Builds can use a large amount of CPU and memory. During a build, deployed resources on this server can become slow or unreachable."
    actions={['Enable builds on this deployment server.']} onsubmit={confirmRole}>
    {#snippet trigger()}
        <button id="server-role-confirmation-trigger" type="button" class="hidden" aria-hidden="true"></button>
    {/snippet}
</ModalConfirmation>
