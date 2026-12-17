<script lang="ts" module>
    export type TransferLogEntry = { key: string; level: string; time: string; message: string };
    export type TransferMigration = {
        status: string | null;
        phase: string | null;
        targetUrl: string;
        error: string;
        log: TransferLogEntry[];
        checklist: string[];
        hasTargetServerUrl: boolean;
        targetServerUrl: string | null;
        /** null: the transfer has no warnings (Livewire refreshMigration() keeps its list). */
        warnings: string[] | null;
    };
    export type TransferState = {
        exportId: string | null;
        transferredAway: boolean;
        markerConflict: { instanceUrl: string } | null;
        transferBack: { from: string; at: string } | null;
        migration: TransferMigration | null;
    };
</script>

<script lang="ts">
    // livewire/server/transfer.blade.php (Livewire\Server\Transfer). The transfer and the transfer back post the form
    // and the server answers with the page; a running transfer refreshes every 5 s (refreshMigration()).
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import { requestJson } from '@/components/server/api';
    import type { ServerLayoutData } from '@/components/server/types';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';

    type TransferForm = { targetUrl: string; managerUrl: string; thisInstanceUrl: string };

    let { serverLayout, isLocalhost, transfer, form: serverForm, canUpdate, canTransfer, urls }: {
        serverLayout: ServerLayoutData;
        isLocalhost: boolean;
        transfer: (TransferState & { lastWarnings: string[] }) | null;
        form: TransferForm;
        canUpdate: boolean;
        canTransfer: boolean;
        urls: { migrate: string; transferBack: string; status: string };
    } = $props();

    let form = $state<TransferForm>({ targetUrl: '', managerUrl: '', thisInstanceUrl: '' });
    let targetToken = $state('');
    let managerToken = $state('');
    let transferState = $state<TransferState | null>(null);
    let lastWarnings = $state<string[]>([]);
    let running = $state<'migrate' | 'back' | null>(null);

    $effect.pre(() => {
        const nextForm = serverForm;
        const nextTransfer = transfer;
        untrack(() => {
            form = { ...nextForm };
            // Public properties are sent to the browser with every response, so the tokens are emptied.
            targetToken = '';
            managerToken = '';
            transferState = nextTransfer;
            lastWarnings = nextTransfer?.lastWarnings ?? [];
        });
    });

    const migration = $derived(transferState?.migration ?? null);
    const badge = $derived(
        migration?.status === 'running'
            ? { label: 'Transferring', type: 'warning' as const }
            : transferState?.transferredAway
              ? { label: 'Transferred away', type: 'warning' as const }
              : { label: 'Managed here', type: 'success' as const },
    );

    const escapeHtml = (text: string): string =>
        text.replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[char] ?? char);
    const managerHost = $derived.by(() => {
        try {
            return new URL(form.managerUrl).host;
        } catch {
            return 'an invalid URL';
        }
    });
    const transferBackWarning = $derived(
        `This instance sends a new API token of your team to <strong data-testid="transfer-back-host">${escapeHtml(managerHost)}</strong>. Continue only if you trust that instance.`,
    );

    function post(action: 'migrate' | 'back'): Promise<true> {
        running = action;
        const data = action === 'migrate'
            ? { ...form, targetToken, lastWarnings }
            : { ...form, managerToken, lastWarnings };

        return new Promise((resolve) => {
            router.post(action === 'migrate' ? urls.migrate : urls.transferBack, data, {
                preserveScroll: true,
                preserveState: true,
                onFinish: () => {
                    running = null;
                    resolve(true);
                },
            });
        });
    }

    /** Livewire refreshMigration() (wire:poll.5s while the transfer runs). */
    $effect(() => {
        if (migration?.status !== 'running') {
            return;
        }
        const timer = setInterval(async () => {
            if (document.visibilityState !== 'visible') {
                return;
            }
            const next = await requestJson<TransferState>(urls.status);
            if (next) {
                transferState = next;
                lastWarnings = next.migration?.warnings ?? lastWarnings;
            }
        }, 5000);
        return () => clearInterval(timer);
    });

    const logClass = (level: string): string | false =>
        ({
            success: 'text-success',
            error: 'text-error',
            warning: 'text-warning',
            info: 'text-neutral-600 dark:text-fg-dim',
        })[level] ?? false;
</script>

<ServerLayout {serverLayout} activeMenu="transfer">
    <div class="application-settings-form flex w-full flex-col gap-6">
        {#if isLocalhost || !transferState}
            <SettingsSection id="server-transfer-section" title="Transfer server"
                helper="Move this server’s control-plane config to another Coolify instance (same physical host).">
                <Callout type="warning" title="Localhost cannot be transferred">
                    The Coolify host (localhost) cannot be transferred between instances.
                </Callout>
            </SettingsSection>
        {:else}
            <SettingsSection id="server-transfer-section" title="Transfer server"
                helper="Move this server’s control-plane config to another Coolify instance (same physical host).">
                {#snippet actions()}
                    <StatusBadge label={badge.label} type={badge.type} tooltip={transferState?.exportId ? `Export ID: ${transferState.exportId}` : null} />
                {/snippet}

                <div class="flex flex-col gap-4">
                    {#if !transferState.transferredAway && transferState.markerConflict}
                        <div data-testid="owner-marker-conflict">
                            <Callout type="warning" title="Another instance may claim this server">
                                The owner file on the server names a claim of
                                {transferState.markerConflict.instanceUrl || 'an unknown instance'}, but it is older than the
                                claim of this instance or its URL is not valid, so this instance keeps managing the server.
                                If you did not transfer the server, check who can write files on it.
                            </Callout>
                        </div>
                    {/if}
                    {#if transferState.transferredAway}
                        <div>
                            <h3 class="text-sm font-semibold text-neutral-950 dark:text-fg">Transfer back</h3>
                            <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                                Undo the transfer. The instance that manages the server now transfers it back here,
                                with all changes made there. This archive is replaced only when the import here
                                succeeds. If the other instance is lost, use Enable management on the server page.
                            </p>
                        </div>
                        <div class="flex flex-col gap-3 md:max-w-xl">
                            <Input id="managerUrl" label="Instance that manages the server now" required placeholder="https://coolify.example.com"
                                helper="The Coolify instance that this server was transferred to." bind:value={form.managerUrl} />
                            <Input id="managerToken" type="password" label="API token of that instance" required
                                placeholder="Paste token from that instance" autocomplete="off"
                                helper="A token with root, or with read:sensitive and write, from an admin or owner of that instance." bind:value={managerToken} />
                            <Input id="thisInstanceUrl" label="URL of this instance" required
                                helper="The URL at which the other instance reaches this instance. This instance gives it a token that expires in 1 hour."
                                bind:value={form.thisInstanceUrl} />
                        </div>
                        <div>
                            <ModalConfirmation title="Transfer this server back?" confirmWithText={false} confirmWithPassword={false}
                                step2ButtonText="Transfer back" warningMessage={transferBackWarning}
                                actions={[
                                    'The other instance checks the server, this instance, and the tokens. If a check fails, nothing changes.',
                                    'The other instance transfers the server, its resources, and its credentials back here.',
                                    'This archive is replaced by the transferred server, and the other instance keeps an archive.',
                                ]}
                                onsubmit={() => post('back')}>
                                {#snippet trigger()}
                                    <Button authDisabled={!canUpdate} disabled={!canUpdate || running === 'back'}>
                                        {running === 'back' ? 'Running checks…' : 'Transfer back'}
                                    </Button>
                                {/snippet}
                            </ModalConfirmation>
                        </div>
                        {#if transferState.transferBack}
                            <Callout type="info" title="Transfer back started">
                                {transferState.transferBack.from} started the transfer back at
                                {transferState.transferBack.at}. Reload this page in a minute.
                                When the transfer finishes, this instance manages the server again. If it does not, read
                                the transfer log of the server on the other instance.
                            </Callout>
                        {/if}
                    {:else}
                        <div>
                            <h3 class="text-sm font-semibold text-neutral-950 dark:text-fg">Transfer to another instance</h3>
                            <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                                Enter the target Coolify URL and an API token from that instance (root recommended).
                                This exports the server and imports it on the target, which then manages it. Management
                                is then disabled here.
                            </p>
                        </div>
                        <div class="flex flex-col gap-3 md:max-w-xl">
                            <Input id="targetUrl" label="Target instance URL" required placeholder="https://coolify.example.com"
                                helper="Base URL of the other Coolify instance (no trailing path). It must use https." bind:value={form.targetUrl} />
                            <Input id="targetToken" type="password" label="Target API token" required
                                placeholder="Paste token from target instance" autocomplete="off"
                                helper="Create a token on the target with root (or write + deploy). It is only used for this request." bind:value={targetToken} />
                        </div>
                        <div>
                            <ModalConfirmation title="Transfer this server?" confirmWithText={false} confirmWithPassword={false}
                                step2ButtonText="Transfer server"
                                warningMessage="All secrets of this server and its resources are sent to the target instance: private keys, credentials, and every environment variable value, also locked ones. Continue only if you trust that instance."
                                actions={[
                                    'Coolify first checks this server, the target instance, and the token. If a check fails, nothing is changed.',
                                    'The server will be transferred to the target instance.',
                                    'Automations for this server will be disabled on this instance.',
                                ]}
                                onsubmit={() => post('migrate')}>
                                {#snippet trigger()}
                                    <Button authDisabled={!canTransfer} disabled={!canTransfer || running === 'migrate'}>
                                        {running === 'migrate' ? 'Running checks…' : 'Transfer server'}
                                    </Button>
                                {/snippet}
                            </ModalConfirmation>
                        </div>
                    {/if}

                    {#if migration?.status === 'running'}
                        <div>
                            <Callout type="info" title="Transfer in progress">
                                The server is being transferred to {migration.targetUrl}. You can
                                leave this page; the transfer continues in the background.
                            </Callout>
                        </div>
                    {:else if migration?.status === 'failed'}
                        <Callout type="danger" title={migration.phase === 'checks' ? 'A check failed. The transfer did not start.' : 'Transfer failed'}>
                            {#if migration.log.length > 0}
                                See the transfer log below for details.
                            {:else}
                                {migration.error}
                            {/if}
                        </Callout>
                    {:else if migration?.status === 'unknown'}
                        <Callout type="warning" title="Transfer result unknown">
                            The transfer stopped before this instance could confirm the result. Check whether
                            {migration.targetUrl} manages this server. If it does, call
                            <code>POST /api/v1/servers/{serverLayout.uuid}/transfer/complete</code> on this instance.
                            If it does not, transfer again.
                        </Callout>
                    {:else if migration?.status === 'succeeded'}
                        <Callout type="success" title="Transfer finished">
                            {migration.targetUrl} now manages this server. Automations are
                            disabled on this instance.
                        </Callout>
                        {#if migration.checklist.length > 0 || migration.hasTargetServerUrl}
                            <div data-testid="post-transfer-checklist">
                                <h3 class="text-sm font-semibold text-neutral-950 dark:text-fg">Finish the transfer on the target</h3>
                                <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                                    The target shows these steps on the server page, checks them where it can, and keeps
                                    their state.
                                    {#if migration.targetServerUrl}
                                        <a href={migration.targetServerUrl} target="_blank" rel="noopener noreferrer" class="underline">Open the server on the target</a>.
                                    {/if}
                                </p>
                                {#if migration.checklist.length > 0}
                                    <ul class="mt-2 list-disc space-y-1 pl-5 text-xs leading-5 text-neutral-600 dark:text-fg-dim">
                                        {#each migration.checklist as step, index (index)}
                                            <li>{step}</li>
                                        {/each}
                                    </ul>
                                {/if}
                            </div>
                        {/if}
                    {/if}
                    {#if migration && migration.log.length > 0}
                        <div>
                            <h3 class="text-sm font-semibold text-neutral-950 dark:text-fg">Transfer log</h3>
                            <ol class="mt-2 flex flex-col gap-1 rounded-lg border border-neutral-200 bg-neutral-50 p-3 font-mono text-xs dark:border-coolgray-300 dark:bg-coolgray-100"
                                data-testid="transfer-log">
                                {#each migration.log as entry (entry.key)}
                                    <li class={['flex gap-3', logClass(entry.level)]}>
                                        <span class="shrink-0 text-neutral-400">{entry.time}</span>
                                        <span class="break-words">{entry.message}</span>
                                    </li>
                                {/each}
                            </ol>
                        </div>
                    {/if}
                    {#if lastWarnings.length > 0}
                        <Callout type="warning" title="Warnings">
                            <ul class="mt-2 list-disc space-y-1 pl-5 text-sm">
                                {#each lastWarnings as warning, index (index)}
                                    <li>{warning}</li>
                                {/each}
                            </ul>
                        </Callout>
                    {/if}
                </div>
            </SettingsSection>
        {/if}
    </div>
</ServerLayout>
