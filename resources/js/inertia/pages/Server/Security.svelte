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
    import PrivateKeyRotate, { type PrivateKeyRotation } from '@/components/security/PrivateKeyRotate.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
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
    type Algorithm = { name: string | null; badge: { label: string; type: string } | null };
    type PostQuantum = {
        software: string | null;
        keyExchange: Algorithm;
        hostKey: Algorithm;
        privateKey: (Algorithm & { label: string; url: string; isPostQuantum: boolean }) | null;
        isPostQuantumKeyExchange: boolean | null;
        rotate: { rotation: PrivateKeyRotation; urls: { rotate: string; editor: string } } | null;
    };

    let { serverLayout, hostKey, terminalEnabled, postQuantum: initialPostQuantum, urls }: {
        serverLayout: ServerLayoutData;
        hostKey: HostKey;
        terminalEnabled: boolean;
        postQuantum: PostQuantum;
        urls: { hostKey: string; terminal: string; connection: string; patches: string; postQuantumCheck: string };
    } = $props();

    // svelte-ignore state_referenced_locally (the check answers with the new state)
    let postQuantum = $state(initialPostQuantum);
    let checking = $state(false);
    let rotationTimer: ReturnType<typeof setTimeout> | undefined;

    /** PostQuantumReadiness::check() ("Check") and checkWhenUnknown() (wire:init). */
    async function checkPostQuantum(onlyWhenUnknown: boolean): Promise<void> {
        checking = true;
        try {
            const body = await requestJson<{ postQuantum: PostQuantum; toast: JsonToast | null }>(urls.postQuantumCheck, { method: 'POST', data: { onlyWhenUnknown } });
            if (body) {
                postQuantum = body.postQuantum;
                if (body.toast) {
                    toast(body.toast.type, body.toast.title, body.toast.description ?? '');
                }
            }
        } finally {
            checking = false;
        }
    }

    /** wire:poll.3s of the rotate dialog while a rotation runs: the editor endpoint answers with the rotation state. */
    async function loadRotation(): Promise<void> {
        clearTimeout(rotationTimer);
        const rotate = postQuantum.rotate;
        if (!rotate) {
            return;
        }
        const body = await requestJson<{ rotation: PrivateKeyRotation | null }>(rotate.urls.editor);
        if (body?.rotation && postQuantum.rotate) {
            postQuantum.rotate.rotation = body.rotation;
            if (body.rotation.isRunning) {
                rotationTimer = setTimeout(loadRotation, 3000);
            } else {
                // The server moved to the new key: show it in the rows.
                void checkPostQuantum(true);
            }
        }
    }

    onMount(() => {
        void checkPostQuantum(true);
    });

    $effect(() => () => clearTimeout(rotationTimer));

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

    const pqLabel = 'text-sm font-medium text-neutral-950 dark:text-fg';
    const pqMuted = 'text-xs text-neutral-500 dark:text-fg-dim';

    const hostKeySource = $derived(hostKey.pendingKeyHash ?? 'none');
</script>

{#snippet algorithm(value: Algorithm)}
    {#if value.badge === null}
        <span class="text-xs text-neutral-400 dark:text-fg-faint">Unknown</span>
    {:else}
        <span class="inline-flex min-w-0 items-center gap-2">
            <StatusBadge label={value.badge.label} type={value.badge.type as StatusBadgeType} />
            <span class="truncate font-mono text-xs text-neutral-500 dark:text-fg-dim">{value.name}</span>
        </span>
    {/if}
{/snippet}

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
                            <Reicon name="keys" />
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
            <SettingsSection id="server-post-quantum-section" title="Post quantum readiness">
                {#snippet helper()}
                    Post quantum cryptography stays safe when quantum computers can break today's encryption.<br><br>The key exchange matters now, because SSH traffic recorded today could be decrypted later. The host key and the Coolify key matter only once such a computer exists.
                {/snippet}
                {#snippet actions()}
                    <div class="flex items-center gap-2">
                        <Button class="normal-case!" loading={checking} onclick={() => checkPostQuantum(false)}>
                            <Reicon name="refresh" class="size-3.5" />
                            Check
                        </Button>
                        {#if postQuantum.rotate}
                            <PrivateKeyRotate rotation={postQuantum.rotate.rotation} rotateUrl={postQuantum.rotate.urls.rotate}
                                keyType="mldsa44-ed25519" canDelete={false} onstarted={loadRotation} ondeleteoldkey={() => {}} />
                        {/if}
                    </div>
                {/snippet}

                <div class={['grid grid-cols-[11rem_minmax(0,1fr)] items-center gap-x-6 gap-y-4', checking && 'opacity-50']}>
                    <span class={pqLabel}>SSH server</span>
                    <span class="{pqMuted} font-mono">{postQuantum.software ?? 'Unknown'}</span>

                    <span class={pqLabel}>Key exchange</span>
                    {@render algorithm(postQuantum.keyExchange)}

                    <div>
                        <p class={pqLabel}>Host key</p>
                        <p class={pqMuted}>Proves the server's identity</p>
                    </div>
                    {@render algorithm(postQuantum.hostKey)}

                    <div>
                        <p class={pqLabel}>Coolify key</p>
                        <p class={pqMuted}>Coolify logs in with it</p>
                    </div>
                    <div class="flex min-w-0 items-center gap-2">
                        {@render algorithm(postQuantum.privateKey ?? { name: null, badge: null })}
                        {#if postQuantum.privateKey}
                            <AppLink class="{pqMuted} truncate underline" href={postQuantum.privateKey.url}>{postQuantum.privateKey.label}</AppLink>
                        {/if}
                    </div>
                </div>

                {#if postQuantum.isPostQuantumKeyExchange === false}
                    <p class="mt-5 text-[13px] leading-5 text-neutral-600 dark:text-fg-dim">
                        Update OpenSSH on the server to 9.0 or newer for a post quantum key exchange, for example with
                        Ubuntu 24.04 or Debian 12.
                    </p>
                {:else if postQuantum.isPostQuantumKeyExchange && postQuantum.privateKey && !postQuantum.privateKey.isPostQuantum}
                    <p class="mt-5 text-[13px] leading-5 text-neutral-600 dark:text-fg-dim">
                        The post quantum key exchange already keeps the SSH traffic private with this key. Post quantum keys
                        need OpenSSH 10.6 or newer on the server, and many SSH clients and GitHub do not support them yet.
                    </p>
                {/if}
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
                        <Reicon name="browser-terminal" />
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
