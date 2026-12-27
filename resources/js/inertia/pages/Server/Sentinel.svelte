<script lang="ts" module>
    /** The Livewire properties of Livewire\Server\Sentinel that the Connection form saves. */
    export type SentinelForm = {
        sentinelCustomUrl: string | null;
        sentinelToken: string | null;
        isSentinelDebugEnabled: boolean;
        isContainerLogArchiveEnabled: boolean;
        logArchiveMaxFileMb: number | string;
        logArchiveMaxTotalMb: number | string;
        logArchiveRetentionDays: number | string;
        isSentinelPullEnabled: boolean;
    };
    export type SentinelState = { status: string; pushProblem: string | null };
    export type SentinelProps = {
        unavailableReason: string | null;
        buildServerSentinelEnabled: boolean | null;
        isLocalhost: boolean;
        isDev: boolean;
        canUpdate: boolean;
        canManage: boolean;
        form: SentinelForm;
        state: SentinelState;
        restartTimeoutSeconds: number;
        urls: { save: string; instantSave: string; command: string; status: string; logs: string };
    };
</script>

<script lang="ts">
    // livewire/server/sentinel/show.blade.php with livewire/server/sentinel.blade.php (Livewire\Server\Sentinel).
    // The actions answer JSON (Web\Server\ServerSentinelController); the status refreshes every 10 s and on the
    // SentinelRestarted / SentinelSynchronized team events.
    import { router } from '@inertiajs/svelte';
    import { tick } from 'svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import { listenTeamEvent, requestJson, showToasts, type ServerToast } from '@/components/server/api';
    import type { ServerLayoutData } from '@/components/server/types';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { toast } from '@/lib/toast';
    import { onPropReload } from '@/lib/propReload';

    let { serverLayout, functional, teamId, sentinel }: {
        serverLayout: ServerLayoutData;
        functional: boolean;
        /** The server team: Livewire listens on its channel, not on the session team. */
        teamId: number;
        sentinel: SentinelProps | null;
    } = $props();

    type ActionAnswer = { toasts?: ServerToast[]; restarting?: boolean; form?: SentinelForm };

    const imageKey = $derived(`sentinel_custom_docker_image_${serverLayout.uuid}`);

    const emptyForm: SentinelForm = {
        sentinelCustomUrl: null,
        sentinelToken: null,
        isSentinelDebugEnabled: false,
        isContainerLogArchiveEnabled: true,
        logArchiveMaxFileMb: '',
        logArchiveMaxTotalMb: '',
        logArchiveRetentionDays: '',
        isSentinelPullEnabled: false,
    };
    // svelte-ignore state_referenced_locally
    let form = $state<SentinelForm>({ ...(sentinel?.form ?? emptyForm) });
    // The values the server last saw (the Livewire snapshot that wire:dirty compares with).
    // svelte-ignore state_referenced_locally
    let snapshot = $state<SentinelForm>({ ...(sentinel?.form ?? emptyForm) });
    // svelte-ignore state_referenced_locally
    let status = $state(sentinel?.state.status ?? 'out_of_sync');
    // svelte-ignore state_referenced_locally
    let pushProblem = $state<string | null>(sentinel?.state.pushProblem ?? null);
    let restartRequestedAt: number | null = null;
    let saving = $state(false);
    let running = $state<string | null>(null);
    let customImage = $state('');

    onPropReload('sentinel', () => {
        if (!sentinel) {
            return;
        }
        form = { ...sentinel.form };
        snapshot = { ...sentinel.form };
        status = sentinel.state.status;
        pushProblem = sentinel.state.pushProblem;
        restartRequestedAt = null;
    });

    $effect(() => {
        customImage = localStorage.getItem(imageKey) || '';
    });

    /** The x-unsaved-bar targets. */
    type TextField = 'sentinelCustomUrl' | 'sentinelToken' | 'logArchiveMaxFileMb' | 'logArchiveMaxTotalMb' | 'logArchiveRetentionDays';
    const textFields: TextField[] = ['sentinelCustomUrl', 'sentinelToken', 'logArchiveMaxFileMb', 'logArchiveMaxTotalMb', 'logArchiveRetentionDays'];
    const isDirty = (field: TextField): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived(textFields.some((field) => isDirty(field)));

    const statusLabel = $derived(({ restarting: 'Restarting', waiting: 'Waiting for first report', in_sync: 'In sync' } as Record<string, string>)[status] ?? 'Out of sync');
    const statusType = $derived<StatusBadgeType>(status === 'in_sync' ? 'success' : status === 'out_of_sync' ? 'warning' : 'neutral');

    /** Livewire Sentinel::isPushUrlInsecure(), from the saved Coolify URL. In pull mode Sentinel does not push. */
    const pushUrlInsecure = $derived.by(() => {
        const url = snapshot.sentinelCustomUrl ?? '';
        if (snapshot.isSentinelPullEnabled || (sentinel?.isLocalhost && url === 'http://coolify:8080') || !url.toLowerCase().startsWith('http://')) {
            return false;
        }
        return true;
    });

    /** escapeshellarg(rtrim($sentinelCustomUrl, '/') . '/api/health'). */
    const healthCommand = $derived(`curl -fsS '${`${(snapshot.sentinelCustomUrl ?? '').replace(/\/+$/, '')}/api/health`.replace(/'/g, "'\\''")}'`);

    /** Livewire setSentinelRestarting(): the badge shows "Restarting", and the sidebar waits for the first report. */
    function setRestarting(): void {
        if (!sentinel) {
            return;
        }
        status = 'restarting';
        restartRequestedAt = Date.now();
        window.dispatchEvent(new CustomEvent('sentinel-status-changed', {
            detail: { outOfSync: false, expiresInMilliseconds: sentinel.restartTimeoutSeconds * 1000 },
        }));
    }

    function apply(answer: ActionAnswer | null, syncForm = true): void {
        if (!answer) {
            return;
        }
        if (answer.restarting) {
            setRestarting();
        }
        if (answer.form && syncForm) {
            form = { ...answer.form };
            snapshot = { ...answer.form };
        }
        showToasts(answer.toasts);
    }

    async function submit(): Promise<void> {
        if (!sentinel || saving) {
            return;
        }
        const sent = { ...form };
        snapshot = { ...sent };
        saving = true;
        try {
            apply(await requestJson<ActionAnswer>(sentinel.urls.save, { method: 'POST', data: sent }));
        } finally {
            saving = false;
        }
    }

    async function instantSave(): Promise<void> {
        if (!sentinel) {
            return;
        }
        apply(await requestJson<ActionAnswer>(sentinel.urls.instantSave, { method: 'POST', data: { ...form } }));
    }

    async function command(name: 'restart' | 'regenerate-token' | 'restore-defaults' | 'toggle-build-server', image: string | null = null): Promise<void> {
        if (!sentinel || running) {
            return;
        }
        running = name;
        try {
            const answer = await requestJson<ActionAnswer>(sentinel.urls.command, { method: 'POST', data: { command: name, customImage: image } });
            if (answer && name === 'restore-defaults' && answer.form) {
                // @sentinel-defaults-restored.window: the development image override is cleared.
                localStorage.removeItem(imageKey);
                customImage = '';
            }
            if (answer && name === 'toggle-build-server') {
                await new Promise<void>((resolve) => router.reload({
                    only: ['sentinel', 'serverLayout'],
                    onFinish: () => resolve(),
                }));
                await tick();
            }
            apply(answer);
        } finally {
            running = null;
        }
    }

    function applyCustomImage(): Promise<void> {
        localStorage.setItem(imageKey, customImage);
        return command('restart', customImage || null);
    }

    /** Livewire Sentinel::refreshSentinelStatus() (wire:poll.10s). */
    async function refreshStatus(): Promise<void> {
        if (!sentinel) {
            return;
        }
        if (status === 'restarting' && restartRequestedAt !== null && restartRequestedAt > Date.now() - sentinel.restartTimeoutSeconds * 1000) {
            return;
        }
        const next = await requestJson<SentinelState>(sentinel.urls.status);
        if (next) {
            status = next.status;
            pushProblem = next.pushProblem;
        }
    }

    $effect(() => {
        if (!sentinel || sentinel.unavailableReason) {
            return;
        }
        const timer = setInterval(() => {
            if (document.visibilityState === 'visible') {
                refreshStatus();
            }
        }, 10000);
        const uuid = serverLayout.uuid;
        const stops = [
            listenTeamEvent(teamId, 'SentinelRestarted', async (payload) => {
                if (payload.serverUuid !== uuid) {
                    return;
                }
                restartRequestedAt = null;
                status = 'out_of_sync';
                await refreshStatus();
                toast('success', 'Success', 'Sentinel has been restarted successfully.');
            }),
            listenTeamEvent(teamId, 'SentinelSynchronized', (payload) => {
                if (payload.serverUuid === uuid) {
                    restartRequestedAt = null;
                    status = 'in_sync';
                }
            }),
        ];
        return () => {
            clearInterval(timer);
            stops.forEach((stop) => stop());
        };
    });
</script>

<ServerLayout {serverLayout} activeMenu="sentinel" activeSubMenu="configuration">
    {#if functional && sentinel}
        <div class="w-full">
            <div class="application-settings-form flex w-full flex-col gap-6">
                <form onsubmit={(event) => { event.preventDefault(); submit(); }} class="contents">
                    <UnsavedBar dirty={formDirty} {saving} onsave={submit} />

                    <SettingsSection id="server-sentinel-overview-section" title="Sentinel"
                        helper="Monitor server and container health while collecting historical metrics.">
                        {#snippet actions()}
                            <div class="flex items-center gap-2">
                                {#if sentinel.unavailableReason}
                                    <StatusBadge status="Unavailable" type="neutral" />
                                {:else}
                                    <StatusBadge status={statusLabel} type={statusType} />
                                    <Button authDisabled={!sentinel.canUpdate} disabled={!sentinel.canUpdate} loading={running === 'restart'}
                                        onclick={() => command('restart', sentinel.isDev ? customImage || null : null)}>
                                        <Reicon name="refresh" class="size-3.5" />
                                        {status === 'in_sync' ? 'Restart' : 'Sync'}
                                    </Button>
                                {/if}
                            </div>
                        {/snippet}

                        {#if sentinel.buildServerSentinelEnabled !== null}
                            <div class="flex flex-wrap items-center justify-between gap-3">
                                <p class="text-sm text-neutral-500 dark:text-fg-dim">
                                    Sentinel is optional on build servers. Turn it on to collect CPU, memory, network, and disk metrics during builds.
                                </p>
                                {#if sentinel.canManage}
                                    <Button loading={running === 'toggle-build-server'} disabled={!!running || saving || formDirty}
                                        onclick={() => command('toggle-build-server')}>
                                        {sentinel.buildServerSentinelEnabled ? 'Turn off Sentinel' : 'Turn on Sentinel'}
                                    </Button>
                                {/if}
                            </div>
                        {/if}

                        {#if sentinel.unavailableReason}
                            <p class="text-sm text-neutral-500 dark:text-fg-dim">{sentinel.unavailableReason}</p>
                        {:else if status === 'out_of_sync'}
                            <Callout type="warning" title="Sentinel is out of sync">
                                <div class="space-y-3">
                                    <p>Sentinel has not reported within the expected interval. Check these items before syncing again:</p>
                                    {#if pushProblem}
                                        <p><span class="font-medium">Last error:</span> <code class="break-all">{pushProblem}</code></p>
                                    {/if}
                                    <ul class="list-disc space-y-1 pl-4">
                                        <li>Confirm that the <code>coolify-sentinel</code> container is running.</li>
                                        <li>
                                            <AppLink class="font-medium underline underline-offset-2" href={sentinel.urls.logs}>Open Sentinel logs</AppLink>
                                            and review recent connection or push errors.
                                        </li>
                                        <li>Confirm that the Coolify URL and Sentinel token match this configuration.</li>
                                    </ul>

                                    {#if snapshot.isSentinelPullEnabled}
                                        <p>Coolify reads Sentinel reports over SSH. Confirm that the SSH connection works and that Sentinel is up to date.</p>
                                    {:else if sentinel.isLocalhost}
                                        <p>Sync Sentinel to recreate it on the Coolify Docker network.</p>
                                    {:else}
                                        <div class="space-y-2">
                                            <p>The remote server needs outbound access to this Coolify URL. Sentinel reporting does not require an inbound listening port.</p>
                                            {#if snapshot.sentinelCustomUrl}
                                                <p>
                                                    From the remote server, test
                                                    <code class="break-all">{healthCommand}</code>.
                                                </p>
                                            {:else}
                                                <p>Set a reachable Coolify URL before syncing Sentinel.</p>
                                            {/if}
                                            <p>Check DNS, TLS certificates, outbound firewall rules, and proxy settings.</p>
                                        </div>
                                    {/if}
                                </div>
                            </Callout>
                        {:else if status === 'in_sync'}
                            <p class="text-sm text-neutral-500 dark:text-fg-dim">
                                Sentinel is connected and reporting server health to this Coolify instance.
                            </p>
                        {:else if status === 'restarting'}
                            <p class="text-sm text-neutral-500 dark:text-fg-dim">Sentinel is restarting.</p>
                        {:else}
                            <p class="text-sm text-neutral-500 dark:text-fg-dim">Sentinel started and is waiting for its first authenticated report.</p>
                        {/if}
                    </SettingsSection>

                    {#if !sentinel.unavailableReason}
                        <SettingsSection id="server-sentinel-connection-section" title="Connection"
                            helper="Configure how Sentinel authenticates with and reports to Coolify.">
                            {#snippet actions()}
                                <div class="flex items-center gap-2">
                                    {#if sentinel.canManage}
                                        <ModalConfirmation title="Restore default Sentinel configuration?"
                                            buttonTitle="Restore defaults"
                                            actions={[
                                                'Restore the generated Coolify URL and default collection settings.',
                                                'Clear debug logging and the development image override.',
                                                'The Sentinel token and metrics setting will be preserved.',
                                                'Restart Sentinel to apply the restored configuration.',
                                            ]}
                                            warningMessage="Your custom Sentinel configuration will be replaced with Coolify defaults."
                                            confirmWithText={false} confirmWithPassword={false}
                                            step2ButtonText="Restore defaults"
                                            onsubmit={async () => {
                                                await command('restore-defaults');
                                                return true;
                                            }} />
                                    {/if}
                                    <Button authDisabled={!sentinel.canUpdate} disabled={!sentinel.canUpdate} loading={running === 'regenerate-token'}
                                        onclick={() => command('regenerate-token')}>
                                        Regenerate token
                                    </Button>
                                </div>
                            {/snippet}
                            <div class="flex flex-col gap-4">
                                {#if pushUrlInsecure}
                                    <Callout type="warning" title="Sentinel reports over plain HTTP">
                                        Sentinel sends its token with every report. Over HTTP, the token and the server data are not
                                        encrypted on the network. Set an HTTPS Coolify URL.
                                    </Callout>
                                {/if}
                                <div class="grid gap-4 lg:grid-cols-2">
                                    <Listbox id="isSentinelPullEnabled" label="Report mode" disabled={!sentinel.canUpdate}
                                        helper="Pull: Coolify reads Sentinel data over SSH. Use this when the server cannot reach Coolify (for example, Coolify is on a private network)."
                                        value={form.isSentinelPullEnabled ? 'true' : 'false'}
                                        onchange={(value) => {
                                            form.isSentinelPullEnabled = value === 'true';
                                            return instantSave();
                                        }}
                                        options={[
                                            { value: 'false', label: 'Push: Sentinel sends reports to Coolify' },
                                            { value: 'true', label: 'Pull: Coolify reads reports over SSH' },
                                        ]} />
                                    {#if !form.isSentinelPullEnabled}
                                        <Input id="sentinelCustomUrl" required label="Coolify URL" disabled={!sentinel.canUpdate}
                                            helper="Public URL used by Sentinel to reach this Coolify instance."
                                            bind:value={form.sentinelCustomUrl} dirty={isDirty('sentinelCustomUrl')} />
                                    {/if}
                                    <Input id="sentinelToken" type="password" label="Sentinel token" required disabled={!sentinel.canUpdate}
                                        helper="Authentication token used by Sentinel."
                                        bind:value={form.sentinelToken} dirty={isDirty('sentinelToken')} />
                                </div>
                            </div>
                        </SettingsSection>

                        <SettingsSection id="server-sentinel-container-logs-section" title="Container logs"
                            helper="Sentinel saves the logs of each Coolify container on the server, so you can read them on the Logs page after the container is removed. When you turn this off, the saved logs are deleted. The size and retention limits need Sentinel 1.1.8 or later.">
                            <div class="flex flex-col gap-4">
                                <div class="max-w-xs">
                                    <Listbox id="isContainerLogArchiveEnabled" label="Keep logs of removed containers" disabled={!sentinel.canUpdate}
                                        value={form.isContainerLogArchiveEnabled ? 'true' : 'false'}
                                        onchange={(value) => {
                                            form.isContainerLogArchiveEnabled = value === 'true';
                                            return instantSave();
                                        }}
                                        options={[
                                            { value: 'true', label: 'Enabled' },
                                            { value: 'false', label: 'Disabled' },
                                        ]} />
                                </div>
                                {#if form.isContainerLogArchiveEnabled}
                                    <div class="grid gap-4 lg:grid-cols-3">
                                        <Input id="logArchiveMaxFileMb" type="number" min="1" max="1024" label="File size limit (MB)" required
                                            disabled={!sentinel.canUpdate}
                                            helper="Size at which the log file of a container is rotated. One rotated file is kept."
                                            bind:value={form.logArchiveMaxFileMb} dirty={isDirty('logArchiveMaxFileMb')} />
                                        <Input id="logArchiveMaxTotalMb" type="number" min="1" max="102400" label="Total size limit (MB)" required
                                            disabled={!sentinel.canUpdate}
                                            helper="Total size of all log files. Sentinel deletes the oldest files above it."
                                            bind:value={form.logArchiveMaxTotalMb} dirty={isDirty('logArchiveMaxTotalMb')} />
                                        <Input id="logArchiveRetentionDays" type="number" min="1" max="365" label="Retention (days)" required
                                            disabled={!sentinel.canUpdate}
                                            helper="Sentinel deletes log files that were not written for this many days."
                                            bind:value={form.logArchiveRetentionDays} dirty={isDirty('logArchiveRetentionDays')} />
                                    </div>
                                {/if}
                            </div>
                        </SettingsSection>

                        {#if sentinel.isDev}
                            <SettingsSection id="server-sentinel-development-section" title="Development overrides"
                                helper="Local testing controls that are unavailable in production.">
                                <div class="grid gap-4 lg:grid-cols-2">
                                    <Listbox id="isSentinelDebugEnabled" label="Debug logging"
                                        value={form.isSentinelDebugEnabled ? 'true' : 'false'}
                                        onchange={(value) => {
                                            form.isSentinelDebugEnabled = value === 'true';
                                            return instantSave();
                                        }}
                                        options={[
                                            { value: 'false', label: 'Standard logging' },
                                            { value: 'true', label: 'Enable debug logging' },
                                        ]} />
                                    <div>
                                        <div class="flex items-end gap-2">
                                            <div class="min-w-0 flex-1">
                                                <Input id="sentinelCustomDockerImage" placeholder="sentinel:latest" label="Custom Docker image" disabled={!sentinel.canUpdate}
                                                    helper="Leave empty to use the default Sentinel image." bind:value={customImage} />
                                            </div>
                                            <Button authDisabled={!sentinel.canUpdate} disabled={!sentinel.canUpdate} onclick={applyCustomImage}>
                                                Apply and restart
                                            </Button>
                                        </div>
                                    </div>
                                </div>
                            </SettingsSection>
                        {/if}
                    {/if}
                </form>
            </div>
        </div>
    {:else}
        <div class="application-settings-form w-full">
            <SettingsSection title="Sentinel" helper="Monitor server and container health while collecting metrics.">
                <Empty size="sm" title="Server validation required" description="Validate this server before enabling Sentinel." iconName="dashboard" />
            </SettingsSection>
        </div>
    {/if}
</ServerLayout>
