<script lang="ts">
    // livewire/server/security/index.blade.php (Livewire\Server\Security\Index) with its sections
    // security/host-key.blade.php (HostKey) and security/terminal-access.blade.php (TerminalAccess).
    // A host key change queues a connection check: the page polls it for one minute and loads again when the
    // server state changes, like Index::pollConnectionCheck().
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import { router } from '@inertiajs/svelte';
    import { onMount } from 'svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import { requestJson } from '@/components/server/api';
    import type { ServerLayoutData } from '@/components/server/types';
    import Callout from '@/components/ui/Callout.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import type { ConfirmationPayload, ConfirmationResult } from '@/lib/confirmation';
    import { toast, type ToastType } from '@/lib/toast';

    type HostKey = {
        mode: 'warn' | 'enforce' | 'off' | string;
        instanceMode: string;
        fingerprints: string[];
        pendingFingerprints: string[];
        pendingKeyHash: string | null;
        checkDisabled: boolean;
        checkMode: 'warn' | 'enforce';
        showModeChoice: boolean;
        details: string;
        modeLabel: string;
    };
    type JsonToast = { type: ToastType; title: string; description?: string };

    let { serverLayout, hostKey, terminalEnabled, urls }: {
        serverLayout: ServerLayoutData;
        hostKey: HostKey;
        terminalEnabled: boolean;
        urls: { hostKey: string; terminal: string; connection: string; patches: string };
    } = $props();

    // Links sent before the patching sections got their own page (notifications) end with their section ID.
    onMount(() => {
        if (['#server-patching-overview-section', '#server-package-updates-section', '#server-held-updates-section'].includes(location.hash)) {
            window.location.replace(keepSvelteUi(urls.patches + location.hash));
        }
    });

    /**
     * The confirmation endpoint contract of lib/confirmation.ts, with the `changed` flag of the host key answer:
     * a wrong password returns its message, a refused change shows its error toast and closes the dialog.
     */
    async function post(url: string, payload: ConfirmationPayload | null, data: Record<string, unknown>): Promise<ConfirmationResult> {
        const response = await fetch(url, {
            method: 'POST',
            credentials: 'same-origin',
            headers: {
                Accept: 'application/json',
                'Content-Type': 'application/json',
                'X-Requested-With': 'XMLHttpRequest',
                'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
            },
            body: JSON.stringify({ ...data, password: payload?.password ?? '', selectedActions: payload?.selectedActions ?? [] }),
        });
        const body = (await response.json().catch(() => ({}))) as { toast?: JsonToast; changed?: boolean; message?: string; errors?: Record<string, string[]> };
        if (response.status === 422 && body.errors?.password?.[0]) {
            return body.errors.password[0];
        }
        if (!response.ok) {
            const firstError = body.errors ? Object.values(body.errors)[0]?.[0] : undefined;
            toast('error', 'Error', firstError ?? body.message ?? 'Something went wrong.');
            throw new Error(`Request failed with status ${response.status}.`);
        }
        if (body.toast) {
            toast(body.toast.type, body.toast.title, body.toast.description ?? '');
        }
        router.reload({ only: ['hostKey', 'terminalEnabled'] });
        if (body.changed) {
            waitForConnectionCheck();
        }

        return true;
    }

    let connectionTimer: ReturnType<typeof setTimeout> | undefined;

    /** Index::waitForConnectionCheck() and pollConnectionCheck(): every 3 seconds, at most for one minute. */
    async function waitForConnectionCheck(): Promise<void> {
        clearTimeout(connectionTimer);
        const before = await requestJson<{ functional: boolean }>(urls.connection, { method: 'POST' });
        if (!before) {
            return;
        }
        const deadline = Date.now() + 60_000;
        const poll = async () => {
            const now = await requestJson<{ functional: boolean }>(urls.connection, { method: 'POST' });
            if (now && now.functional !== before.functional) {
                // Load the page again: the top bar and the menu show the old status.
                router.reload();
                return;
            }
            if (Date.now() < deadline) {
                connectionTimer = setTimeout(poll, 3000);
            }
        };
        connectionTimer = setTimeout(poll, 3000);
    }

    $effect(() => () => clearTimeout(connectionTimer));

    const hostKeySource = $derived(hostKey.pendingKeyHash ?? 'none');
</script>

<ServerLayout {serverLayout} activeMenu="security" activeSubMenu="overview">
    <div class="application-settings-form flex w-full min-w-0 flex-col gap-6">
        <div class="application-settings-form flex w-full flex-col gap-6">
            {#if hostKey.pendingFingerprints.length > 0}
                <Callout type="danger" title="The SSH host key of this server changed">
                    {#each hostKey.pendingFingerprints as fingerprint (fingerprint)}
                        <code class="block break-all">{fingerprint}</code>
                    {/each}
                    <p class="mt-2">{hostKey.mode === 'enforce' ? 'Coolify does not connect until you trust or reset the key.' : 'Coolify still connects (warn mode).'}
                        Expected after a reinstall. Otherwise, compare the key on the server before you trust it.</p>
                </Callout>
            {/if}

            <SettingsSection id="server-host-key-section" title="SSH host key">
                {#snippet helper()}
                    Coolify trusts the first host key of the server. Later, a different key is reported (warn mode, the default) or refused (enforce mode). The setting below sets enforce mode for this server only.<br><br>An instance admin sets the mode for all servers with <code>SSH_HOST_KEY_CHECKING=enforce</code> (or <code>warn</code>, <code>off</code>) in <code>/data/coolify/source/.env</code>, then restarts Coolify.
                {/snippet}
                {#snippet badges()}
                    {#if hostKey.pendingFingerprints.length > 0}
                        <StatusBadge status="Key changed" type="error" />
                    {:else if hostKey.mode === 'off'}
                        <StatusBadge status="Check off" type="warning" />
                    {:else if hostKey.fingerprints.length > 0}
                        <StatusBadge status={`Trusted, ${hostKey.mode} mode`} type="success" />
                    {:else}
                        <StatusBadge status="No key yet" type="neutral" />
                    {/if}
                {/snippet}
                {#snippet actions()}
                    {#key `${hostKeySource}-${hostKey.checkDisabled}`}
                        <div class="flex flex-wrap items-center gap-2">
                            {#if hostKey.pendingFingerprints.length > 0}
                                <ModalConfirmation title="Trust the new host key?" temporaryDisableTwoStepConfirmation
                                    buttonTitle="Trust new key"
                                    actions={[
                                        'Coolify trusts the new host key and stops trusting the old key.',
                                        'Only do this after you compared the new key with the key on the server.',
                                    ]}
                                    confirmationText={serverLayout.name} shortConfirmationLabel="Server Name" step3ButtonText="Trust New Key"
                                    isHighlightedButton
                                    onsubmit={(payload) => post(urls.hostKey, payload, { change: 'trust', pendingKeyHash: hostKey.pendingKeyHash })} />
                            {/if}
                            <ModalConfirmation title="Reset the host key?" temporaryDisableTwoStepConfirmation
                                buttonTitle="Reset"
                                actions={[
                                    'Coolify removes the trusted key and the new key.',
                                    'Coolify trusts the key that the server sends on the next connection.',
                                ]}
                                confirmationText={serverLayout.name} shortConfirmationLabel="Server Name" step3ButtonText="Reset Host Key"
                                isErrorButton
                                onsubmit={(payload) => post(urls.hostKey, payload, { change: 'reset' })} />
                            <ModalConfirmation
                                title={hostKey.checkDisabled ? 'Enable the host key check?' : 'Disable the host key check?'}
                                temporaryDisableTwoStepConfirmation
                                buttonTitle={hostKey.checkDisabled ? 'Enable check' : 'Disable check'}
                                actions={hostKey.checkDisabled
                                    ? ['Coolify checks the host key of this server again.']
                                    : [
                                        'Coolify does not check the host key of this server.',
                                        'Use this only for a server that changes its host key often, for example a load balancer address or a server that you rebuild often.',
                                    ]}
                                confirmationText={serverLayout.name} shortConfirmationLabel="Server Name" step3ButtonText="Confirm"
                                isErrorButton={!hostKey.checkDisabled}
                                onsubmit={(payload) => post(urls.hostKey, payload, { change: 'disable', disabled: !hostKey.checkDisabled })} />
                        </div>
                    {/key}
                {/snippet}

                <div class="flex flex-col gap-3 text-sm">
                    {#if hostKey.mode === 'off'}
                        <Callout type="warning" title="The host key check is off">
                            {hostKey.checkDisabled ? 'Disabled for this server.' : 'Disabled for this instance (SSH_HOST_KEY_CHECKING=off).'}
                        </Callout>
                    {/if}

                    <div class="flex min-w-0 items-start gap-3">
                        <div
                            class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                            <Reicon name="keys" class="size-4" />
                        </div>
                        <div class="min-w-0">
                            {#each hostKey.fingerprints as fingerprint (fingerprint)}
                                <code class="block break-all text-xs">{fingerprint}</code>
                            {:else}
                                <p class="font-medium text-neutral-950 dark:text-fg">No key yet</p>
                            {/each}
                            <p class="mt-1 text-xs text-neutral-500 dark:text-fg-dim">
                                {hostKey.details}{hostKey.modeLabel}
                            </p>
                        </div>
                    </div>

                    {#if hostKey.showModeChoice}
                        <div class="max-w-sm">
                            <Listbox id="checkMode" label="When the host key changes" value={hostKey.checkMode}
                                helper="Warn: Coolify connects and reports the new key. Enforce: Coolify refuses to connect until you trust or reset the new key, so deployments, backups, and checks on this server stop. A reinstall of the server also changes the key."
                                options={[
                                    { value: 'warn', label: 'Warn and connect' },
                                    { value: 'enforce', label: 'Refuse to connect (enforce)' },
                                ]}
                                onchange={(value: ListboxValue) => post(urls.hostKey, null, { change: 'mode', mode: value })} />
                        </div>
                    {/if}
                </div>
            </SettingsSection>
        </div>

        <div class="application-settings-form w-full">
            <SettingsSection id="server-terminal-access-section" title="Terminal access"
                helper="Control dashboard terminal access for this server and its containers.">
                {#snippet badges()}
                    <StatusBadge status={terminalEnabled ? 'Enabled' : 'Disabled'} type={terminalEnabled ? 'success' : 'neutral'} />
                {/snippet}
                {#snippet actions()}
                    {#key terminalEnabled}
                        <div>
                            <ModalConfirmation title="Confirm Terminal Access Change?"
                                temporaryDisableTwoStepConfirmation
                                buttonTitle={terminalEnabled ? 'Disable terminal' : 'Enable terminal'}
                                actions={[
                                    terminalEnabled
                                        ? 'Disable terminal access for this server and all of its containers.'
                                        : 'Enable terminal access for this server and all of its containers.',
                                    'The change takes effect immediately for every user.',
                                ]}
                                confirmationText={serverLayout.name} shortConfirmationLabel="Server Name"
                                step3ButtonText={terminalEnabled ? 'Disable Terminal' : 'Enable Terminal'}
                                isHighlightedButton={!terminalEnabled}
                                onsubmit={(payload) => post(urls.terminal, payload, {})} />
                        </div>
                    {/key}
                {/snippet}

                <div class="flex items-start gap-3">
                    <div
                        class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                        <Reicon name="browser-terminal" class="size-4" />
                    </div>
                    <div>
                        <p class="text-sm font-medium text-neutral-950 dark:text-fg">
                            {terminalEnabled ? 'Dashboard terminal is available' : 'Dashboard terminal is blocked'}
                        </p>
                        <p class="mt-1 max-w-xl text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                            This setting applies to every user, including administrators and the team owner.
                            Only administrators and owners can change it.
                        </p>
                    </div>
                </div>
            </SettingsSection>
        </div>
    </div>
</ServerLayout>
