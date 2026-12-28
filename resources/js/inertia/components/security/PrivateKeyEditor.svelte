<script lang="ts" module>
    import type { PrivateKeyRotation } from './PrivateKeyRotate.svelte';

    export type PrivateKeyEditorData = {
        uuid: string;
        name: string;
        description: string | null;
        publicKey: string;
        fingerprint: string | null;
        isGitRelated: boolean;
        isInUse: boolean;
        weak: { type: string; bits: number; minStrongRsaBits: number; isOnlyGithubAppKey: boolean } | null;
        usages: { counts: Record<string, number>; matches: number; rows: { type: string; name: string; url: string | null }[] };
        canUpdate: boolean;
        canDelete: boolean;
        skipPassword: boolean;
        rotation: PrivateKeyRotation | null;
        urls: { update: string; delete: string; reveal: string; rotate: string };
    };
</script>

<script lang="ts">
    // The "Edit Private Key" dialog of livewire/security/private-key/index.blade.php: its loading state, then
    // livewire/security/private-key/show.blade.php (Livewire\Security\PrivateKey\Show) with
    // private-key/partials/key-field.blade.php and the rotate dialog. The data comes from the editor endpoint; the
    // private key itself only from "Reveal key", and only into this component's state.
    import { router, useForm } from '@inertiajs/svelte';
    import { requestJson } from '@/lib/http';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import type { ConfirmationPayload } from '@/lib/confirmation';
    import { postAction } from './api';
    import PrivateKeyRotate from './PrivateKeyRotate.svelte';

    let { editorUrl, name: initialName, description: initialDescription, onclose }: {
        editorUrl: string;
        /** The values of the row, shown while the editor loads. */
        name: string;
        description: string;
        /** Closes the dialog (Livewire privateKeyUpdated / privateKeyDeleted). */
        onclose: () => void;
    } = $props();

    let data = $state<PrivateKeyEditorData | null>(null);
    const form = useForm({ name: '', description: '', newPrivateKey: '', isGitRelated: false });
    const errors = $derived(form.errors as Record<string, string | undefined>);
    let deleteOpen = $state(false);
    let deleting = $state(false);
    let isInUse = $state(false);

    // key-field.blade.php
    let replacing = $state(false);
    let askPassword = $state(false);
    let password = $state('');
    let revealed = $state('');
    let revealing = $state(false);
    let skipPassword = $state(false);

    // The "Used by" search (wire:model.live.debounce.300ms="usageSearch").
    let usageSearch = $state('');
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    let pollTimer: ReturnType<typeof setTimeout> | undefined;
    let closed = false;

    async function load(fill: boolean, quiet = false): Promise<void> {
        const url = usageSearch.trim() ? `${editorUrl}?search=${encodeURIComponent(usageSearch)}` : editorUrl;
        const next = await requestJson<PrivateKeyEditorData>(url, { quiet });
        if (closed || !next) {
            return;
        }
        data = next;
        isInUse = next.isInUse;
        if (fill) {
            form.name = next.name;
            form.description = next.description ?? '';
            form.newPrivateKey = '';
            form.isGitRelated = next.isGitRelated;
            skipPassword = next.skipPassword;
        }
        // wire:poll.3s of the rotate dialog while a rotation runs.
        clearTimeout(pollTimer);
        if (next.rotation?.isRunning) {
            pollTimer = setTimeout(() => load(false, true), 3000);
        }
    }

    $effect(() => {
        void load(true);

        return () => {
            closed = true;
            clearTimeout(searchTimer);
            clearTimeout(pollTimer);
            hide();
        };
    });

    function searchChanged(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => load(false), 300);
    }

    const counts = $derived(Object.entries(data?.usages.counts ?? {}));
    const countSum = $derived(counts.reduce((sum, [, count]) => sum + count, 0));
    const serverCount = $derived(data?.usages.counts.Server ?? 0);
    const countSummary = $derived(counts.map(([type, count]) => `${count} ${(count === 1 ? type : `${type}s`).toLowerCase()}`).join(' · '));

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        if (!data) {
            return;
        }
        form.post(data.urls.update, {
            preserveScroll: true,
            preserveState: true,
            only: ['privateKeys', 'errors'],
            onSuccess: (page) => {
                if ((page as { flash?: Record<string, unknown> }).flash?.privateKeyUpdated) {
                    replacing = false;
                    onclose();
                }
            },
        });
    }

    async function remove(payload: ConfirmationPayload): Promise<true> {
        if (!data) {
            return true;
        }
        deleting = true;
        try {
            const body = await postAction(data.urls.delete, {}, payload);
            if (body.deleted) {
                onclose();
                router.reload({ only: ['privateKeys'] });
            } else {
                isInUse = true;
            }
        } finally {
            deleting = false;
        }

        return true;
    }

    async function reveal(): Promise<void> {
        if (replacing || !data) {
            return;
        }
        if (!skipPassword && !password) {
            askPassword = true;
            return;
        }
        const sentPassword = password;
        revealing = true;
        try {
            const body = await postAction(data.urls.reveal, { password });
            const key = typeof body.key === 'string' ? body.key : null;
            password = '';
            if (key && !replacing) {
                revealed = key;
                askPassword = false;
            } else if (!key && !sentPassword) {
                skipPassword = false;
                askPassword = true;
            }
        } catch {
            // The error toast is shown.
        } finally {
            revealing = false;
        }
    }

    function hide(): void {
        revealed = '';
        askPassword = false;
        password = '';
    }

    function toggleReplace(): void {
        replacing = !replacing;
        if (replacing) {
            hide();
        } else {
            form.newPrivateKey = '';
        }
    }
</script>

{#if !data}
    <div aria-label="Loading private key editor" class="flex w-full flex-col gap-4">
        <div class="grid gap-4 lg:grid-cols-2">
            <Input label="Name" required value={initialName} />
            <Input label="Description" value={initialDescription} />
            <div class="lg:col-span-2">
                <Input label="Public key" loading
                    helper="Copy this value to ~/.ssh/authorized_keys on the target server." />
            </div>
            <div class="lg:col-span-2">
                <div class="mb-1.5 flex items-center justify-between gap-3">
                    <!-- svelte-ignore a11y_label_has_associated_control -->
                    <label class="text-[13px] font-medium">Private key <span class="text-helper">*</span></label>
                    <span class="text-[11px] font-medium text-neutral-400 dark:text-fg-faint">Edit key</span>
                </div>
                <Input loading allowToPeak={false} />
            </div>
        </div>
        <div class="flex items-center justify-between gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
            <Button disabled isError>Delete</Button>
            <Button disabled isHighlighted>Save changes</Button>
        </div>
    </div>
{:else}
    <div>
        <div class="relative">
            <form onsubmit={submit} class={['flex flex-col gap-4', deleting && 'pointer-events-none opacity-50']}>
                {#if data.weak?.isOnlyGithubAppKey}
                    <Callout type="warning" title="Weak key (GitHub App key)">
                        This {data.weak.type} key has {data.weak.bits} bits, which is weaker than Ed25519 keys or RSA keys with {data.weak.minStrongRsaBits} bits or more. GitHub makes GitHub App keys only as RSA 2048 keys, so you cannot replace it with a stronger key now. This causes no problem at the moment: Coolify uses this key only to sign GitHub API tokens, not for SSH.
                    </Callout>
                {:else if data.weak}
                    <Callout type="warning" title="Weak key">
                        This {data.weak.type} key has {data.weak.bits} bits. Attackers can break such keys sooner than Ed25519 keys or RSA keys with {data.weak.minStrongRsaBits} bits or more.
                        {#if data.canUpdate}
                            {#if serverCount > 0}
                                Click <span class="font-semibold">Rotate key</span> to move the servers to a new Ed25519 key.
                            {/if}
                            {#if countSum > serverCount}
                                Replace the key in Git apps and applications by hand.
                            {/if}
                        {/if}
                    </Callout>
                {/if}
                <div class="grid gap-4 lg:grid-cols-2">
                    <Input id="name" label="Name" required disabled={!data.canUpdate} bind:value={form.name} error={errors.name} />
                    <Input id="description" label="Description" disabled={!data.canUpdate} bind:value={form.description} error={errors.description} />
                    <div class="lg:col-span-2">
                        <Input readonly id="public_key" label="Public key" disabled={!data.canUpdate} value={data.publicKey}
                            helper="Copy this value to ~/.ssh/authorized_keys on the target server." />
                    </div>
                    <div class="lg:col-span-2">
                        <Input readonly id="fingerprint" label="Fingerprint" value={data.fingerprint ?? ''} />
                    </div>
                    <div class="lg:col-span-2">
                        <div class="mb-1.5 flex items-center justify-between gap-3">
                            <!-- svelte-ignore a11y_label_has_associated_control -->
                            <label class="text-[13px] font-medium">Private key</label>
                            {#if data.canUpdate}
                                <div class="flex items-center gap-3">
                                    <button type="button"
                                        class="text-[11px] font-medium text-coollabs hover:underline disabled:cursor-not-allowed disabled:no-underline disabled:opacity-50 dark:text-brand-light"
                                        onclick={() => (revealed || askPassword ? hide() : reveal())}
                                        disabled={replacing}>{revealed || askPassword ? 'Hide key' : 'Reveal key'}</button>
                                    <button type="button"
                                        class="text-[11px] font-medium text-coollabs hover:underline dark:text-brand-light"
                                        onclick={toggleReplace}>{replacing ? 'Cancel replace' : 'Replace key'}</button>
                                </div>
                            {/if}
                        </div>
                        {#if !replacing && !revealed && !askPassword}
                            <p class="text-xs text-neutral-500 dark:text-fg-dim">
                                The private key is stored encrypted and is not shown. Use the public key and the fingerprint to identify it.
                            </p>
                        {/if}
                        {#if data.canUpdate}
                            {#if askPassword && !revealed}
                                <div class="flex items-end gap-2">
                                    <div class="flex-1">
                                        <label for="private-key-reveal-password" class="text-[13px] font-medium">Enter your password to reveal the private key</label>
                                        <!-- svelte-ignore a11y_autofocus -->
                                        <input id="private-key-reveal-password" type="password" class="w-full input" bind:value={password} autocomplete="current-password"
                                            onkeydown={(event) => { if (event.key === 'Enter') { event.preventDefault(); void reveal(); } }} placeholder="Enter your password">
                                    </div>
                                    <Button type="button" onclick={reveal} disabled={!password || revealing}>
                                        Reveal
                                    </Button>
                                </div>
                            {/if}
                            {#if revealed}
                                <div>
                                    <pre class="input h-auto! overflow-x-auto whitespace-pre font-mono text-xs">{revealed}</pre>
                                </div>
                            {/if}
                            {#if replacing}
                                <div class="mt-2">
                                    <Textarea rows={10} id="newPrivateKey" monospace bind:value={form.newPrivateKey} error={errors.newPrivateKey}
                                        placeholder="Paste the new private key. Leave empty to keep the stored key." />
                                </div>
                            {/if}
                        {/if}
                    </div>
                    <div class="lg:col-span-2">
                        <div class="mb-1.5 flex items-baseline justify-between gap-3">
                            <!-- svelte-ignore a11y_label_has_associated_control -->
                            <label class="text-[13px] font-medium">Used by</label>
                            {#if counts.length}
                                <span class="text-xs text-neutral-500 dark:text-fg-dim">{countSummary}</span>
                            {/if}
                        </div>
                        {#if !counts.length}
                            <p class="text-xs text-neutral-500 dark:text-fg-dim">Nothing uses this key.</p>
                        {:else}
                            {#if countSum > 5}
                                <input type="search" class="input mb-2" placeholder="Search by name"
                                    aria-label="Search where this key is used" bind:value={usageSearch} oninput={searchChanged}
                                    onkeydown={(event) => event.key === 'Enter' && event.preventDefault()} />
                            {/if}
                            <ul class="max-h-48 divide-y divide-neutral-200 overflow-y-auto rounded-md border border-neutral-200 text-sm dark:divide-white/[0.06] dark:border-white/[0.08]">
                                {#each data.usages.rows as usage (`${usage.type}-${usage.url ?? usage.name}`)}
                                    <li class="flex items-center gap-2 px-3 py-1">
                                        <span class="w-20 shrink-0 text-xs text-neutral-500 dark:text-fg-dim">{usage.type}</span>
                                        {#if usage.url}
                                            <AppLink class="truncate underline" href={usage.url}>{usage.name}</AppLink>
                                        {:else}
                                            <span class="truncate">{usage.name}</span>
                                        {/if}
                                    </li>
                                {:else}
                                    <li class="px-3 py-1 text-xs text-neutral-500 dark:text-fg-dim">No match.</li>
                                {/each}
                                {#if data.usages.matches > data.usages.rows.length}
                                    <li class="px-3 py-1 text-xs text-neutral-500 dark:text-fg-dim">and {data.usages.matches - data.usages.rows.length} more</li>
                                {/if}
                            </ul>
                        {/if}
                    </div>
                </div>
                <div class="flex items-center justify-between gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                    {#if data.canDelete}
                        <ModalConfirmation title="Confirm Private Key Deletion?" isErrorButton buttonTitle="Delete" bind:open={deleteOpen}
                            disabled={isInUse} disabledTooltip="This private key is currently used by a server, application, or Git app and cannot be deleted."
                            actions={['This private key will be permanently deleted.', 'Coolify does not remove its public key from servers. To remove it, rotate the key before you delete it.']}
                            confirmationText={data.name} confirmWithPassword={false} step2ButtonText="Delete private key"
                            onsubmit={remove} />
                    {/if}
                    <div class="flex items-center gap-2">
                        {#if data.canUpdate && data.rotation}
                            <PrivateKeyRotate rotation={data.rotation} rotateUrl={data.urls.rotate} canDelete={data.canDelete}
                                onstarted={() => load(false)} ondeleteoldkey={() => (deleteOpen = true)} />
                        {/if}
                        <Button type="submit" isHighlighted loading={form.processing}>Save changes</Button>
                    </div>
                </div>
            </form>
            {#if deleting}
                <div class="absolute inset-0 z-10 flex items-center justify-center rounded-lg bg-white/50 dark:bg-black/40">
                    <Loading text="Deleting private key..." />
                </div>
            {/if}
        </div>
    </div>
{/if}
