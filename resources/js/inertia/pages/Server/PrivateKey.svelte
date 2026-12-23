<script lang="ts">
    // livewire/server/private-key/show.blade.php (Livewire\Server\PrivateKey\Show): the SSH keys of the team, "Use
    // this key", "Check connection", and the "Add" menu (generate a key, or livewire/security/private-key/create.blade.php
    // in a dialog). The page gets the name, description, and public key of each key, never the private key.
    import { router, useForm } from '@inertiajs/svelte';
    import { requestJson } from '@/components/server/api';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { toast } from '@/lib/toast';
    import { cubicBezier } from '@/lib/transitions';

    type PrivateKeyRow = { id: number; name: string; description: string | null; publicKey: string | null; isActive: boolean };

    let { serverLayout, canUpdate, isTransferredAway, privateKeys, create, urls }: {
        serverLayout: ServerLayoutData;
        canUpdate: boolean;
        isTransferredAway: boolean;
        privateKeys: PrivateKeyRow[];
        create: { teamId: number | null; url: string; inspectUrl: string; generateUrl: string } | null;
        urls: { use: string; check: string };
    } = $props();

    let menuOpen = $state(false);
    let manualOpen = $state(false);
    let checking = $state(false);
    let usingKeyId = $state<number | null>(null);

    // x-transition.origin.top.right: scale 95% and fade, 150 ms in, 75 ms out.
    const easing = cubicBezier(0.4, 0, 0.2, 1);
    function menuTransition(_node: Element, { duration }: { duration: number }) {
        return { duration, easing, css: (t: number) => `opacity: ${t}; transform: scale(${0.95 + 0.05 * t}); transform-origin: top right;` };
    }

    function post(url: string, data: Record<string, string | number>, onFinish: () => void): void {
        router.post(url, data, { preserveScroll: true, preserveState: true, onFinish });
    }

    function checkConnection(): void {
        checking = true;
        post(urls.check, {}, () => (checking = false));
    }

    function useKey(privateKeyId: number): void {
        usingKeyId = privateKeyId;
        post(urls.use, { privateKeyId }, () => (usingKeyId = null));
    }

    function generate(type: 'ed25519' | 'rsa' | 'mldsa44-ed25519'): void {
        menuOpen = false;
        if (create) {
            post(create.generateUrl, { type }, () => {});
        }
    }

    // window.copyPublicKeyToClipboard of the Blade view.
    function copyPublicKey(publicKey: string | null | undefined): void {
        if (!publicKey || !navigator.clipboard?.writeText) {
            toast('error', 'Error', 'Failed to copy public key to clipboard.');
            return;
        }
        navigator.clipboard.writeText(publicKey)
            .then(() => toast('success', 'Success', 'Public key copied to clipboard.'))
            .catch(() => toast('error', 'Error', 'Failed to copy public key to clipboard.'));
    }

    // Livewire `copyPublicKeyToClipboard` after a generated key: GenerateServerPrivateKey flashes its public key.
    $effect(() => router.on('flash', (event) => {
        const publicKey = (event.detail.flash as Record<string, unknown> | undefined)?.copyPublicKey;
        if (typeof publicKey === 'string') {
            copyPublicKey(publicKey);
        }
    }));

    // livewire/security/private-key/create.blade.php
    const form = useForm({ name: '', description: '', value: '', teamId: create?.teamId ?? null });
    let publicKey = $state('');
    let valueError = $state<string | null>(null);
    let inspectTimer: ReturnType<typeof setTimeout> | undefined;

    // wire:model.live on the private key: Livewire Create::updated('value') checks the key and derives its public key.
    function valueChanged(): void {
        clearTimeout(inspectTimer);
        inspectTimer = setTimeout(async () => {
            if (!create) {
                return;
            }
            const result = await requestJson<{ publicKey: string; error: string | null }>(create.inspectUrl, { method: 'POST', data: { value: form.value } });
            if (result) {
                publicKey = result.publicKey;
                valueError = result.error;
            }
        }, 150);
    }
    $effect(() => () => clearTimeout(inspectTimer));

    function submitManual(event: SubmitEvent): void {
        event.preventDefault();
        if (create) {
            valueError = null;
            form.post(create.url, { preserveScroll: true, preserveState: true });
        }
    }
</script>

<ServerLayout {serverLayout} activeMenu="private-key">
    <div class="application-settings-form flex w-full flex-col gap-6">
        <SettingsSection id="server-private-keys-section" title="Private key"
            helper="Choose the SSH key Coolify uses to connect to this server." flush>
            {#snippet actions()}
                <div class="flex items-center gap-2">
                    <Button authDisabled={!canUpdate} disabled={!canUpdate} loading={checking} onclick={checkConnection}>
                        <Reicon name="refresh" class="size-3.5" />
                        Check connection
                    </Button>

                    {#if create}
                        <div class="relative" use:clickOutside={() => (menuOpen = false)}>
                            <Button isHighlighted type="button" onclick={() => (menuOpen = !menuOpen)} aria-haspopup="menu" aria-expanded={menuOpen}>
                                <Reicon name="plus" class="size-3.5" />
                                Add
                                <Reicon name="chevron-down" class="size-3 opacity-55" />
                            </Button>
                            {#if menuOpen}
                                <div role="menu" in:menuTransition={{ duration: 150 }} out:menuTransition={{ duration: 75 }}
                                    class="listbox-panel left-auto! right-0! z-[90]! w-64! min-w-64!">
                                    <button type="button" class="listbox-option justify-start! gap-2.5!" onclick={() => generate('ed25519')} role="menuitem">
                                        <Reicon name="keys" class="size-3.5 shrink-0 opacity-70" />
                                        Generate ED25519
                                    </button>
                                    <button type="button" class="listbox-option justify-start! gap-2.5!" onclick={() => generate('rsa')} role="menuitem">
                                        <Reicon name="keys" class="size-3.5 shrink-0 opacity-70" />
                                        Generate RSA
                                    </button>
                                    <button type="button" class="listbox-option justify-start! gap-2.5!" onclick={() => generate('mldsa44-ed25519')} role="menuitem">
                                        <Reicon name="keys" class="size-3.5 shrink-0 opacity-70" />
                                        Generate ML-DSA
                                        <span class="ml-auto text-xs text-neutral-500 dark:text-fg-dim">post quantum</span>
                                    </button>
                                    <button type="button" class="listbox-option justify-start! gap-2.5! w-full" role="menuitem"
                                        onclick={() => { menuOpen = false; manualOpen = true; }}>
                                        <Reicon name="plus" class="size-3.5 shrink-0 opacity-70" />
                                        Add manually
                                    </button>
                                </div>
                            {/if}
                        </div>
                    {/if}
                </div>
            {/snippet}

            {#each privateKeys as privateKey (privateKey.id)}
                <div
                    class="flex flex-col gap-4 border-b border-neutral-200 px-4 py-4 last:border-b-0 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.08]">
                    <div class="flex min-w-0 items-start gap-3">
                        <div
                            class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                            <Reicon name="keys" />
                        </div>
                        <div class="min-w-0 self-center">
                            <div class="flex flex-wrap items-center gap-2">
                                <p class="truncate text-sm font-medium text-neutral-950 dark:text-fg">
                                    {privateKey.name}
                                </p>
                                {#if privateKey.isActive}
                                    <StatusBadge status="Active" type="success" />
                                {/if}
                            </div>
                            {#if privateKey.description}
                                <p class="mt-1 text-xs text-neutral-500 dark:text-fg-dim">
                                    {privateKey.description}
                                </p>
                            {/if}
                        </div>
                    </div>
                    <div class="flex shrink-0 items-center gap-2">
                        <Button onclick={(event) => { event.preventDefault(); copyPublicKey(privateKey.publicKey); }}>
                            Copy public key
                        </Button>
                        {#if !privateKey.isActive && !isTransferredAway}
                            <Button authDisabled={!canUpdate} disabled={!canUpdate} loading={usingKeyId === privateKey.id} onclick={() => useKey(privateKey.id)}>
                                Use this key
                            </Button>
                        {/if}
                    </div>
                </div>
            {:else}
                <Empty size="sm" title="No private keys"
                    description="Add or generate a private key to connect to this server."
                    iconName="keys" />
            {/each}
        </SettingsSection>
    </div>

    {#if create}
        <Modal title="Add Private Key Manually" bind:open={manualOpen}>
            <div class="application-settings-form">
                <form class="flex flex-col gap-4" onsubmit={submitManual}>
                    <div class="grid gap-4 lg:grid-cols-2">
                        <Input id="name" label="Name" required bind:value={form.name} dirty={form.name !== ''} error={form.errors.name} />
                        <Input id="description" label="Description" bind:value={form.description} dirty={form.description !== ''} error={form.errors.description} />
                        <div class="lg:col-span-2">
                            <Textarea id="value" rows={10} monospace placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" label="Private key" required
                                bind:value={form.value} oninput={valueChanged} error={valueError ?? form.errors.value} />
                        </div>
                        <div class="lg:col-span-2">
                            <Input id="publicKey" readonly label="Public key" value={publicKey}
                                helper="Copy this value to ~/.ssh/authorized_keys on the target server." />
                        </div>
                    </div>
                    <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                        <button type="submit" class="button button-highlighted">
                            Continue
                        </button>
                    </div>
                </form>
            </div>
        </Modal>
    {/if}
</ServerLayout>
