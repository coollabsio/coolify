<script lang="ts" module>
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';
    import type { PrivateKeyUrls } from './PrivateKeyCreateModal.svelte';

    export type ManualFormProps = {
        privateKeys: ListboxOption[];
        defaults: { name: string; scanImages: 'on' | 'off' };
        canCreatePrivateKey: boolean;
        teamId: number | null;
        urls: PrivateKeyUrls & { store: string };
    };
</script>

<script lang="ts">
    // livewire/server/new/by-ip.blade.php (Livewire\Server\New\ByIp): "Connect a server" with SSH details.
    import Collapsible from '@/components/ui/Collapsible.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { cubicBezier } from '@/lib/transitions';
    import { requestCreate } from './api';
    import ImageScanningSection from './ImageScanningSection.svelte';
    import PrivateKeyCreateModal, { type PrivateKeysAnswer } from './PrivateKeyCreateModal.svelte';

    let { manual }: { manual: ManualFormProps } = $props();

    // svelte-ignore state_referenced_locally
    let privateKeys = $state(manual.privateKeys);
    // svelte-ignore state_referenced_locally
    const initial = {
        ip: '',
        name: manual.defaults.name,
        description: '',
        user: 'root',
        port: 22 as number | string,
    };
    let fields = $state({ ...initial });
    // The values that Livewire last received, for wire:dirty.
    let synced = $state({ ...initial });
    // svelte-ignore state_referenced_locally
    let privateKeyId = $state<ListboxValue>(privateKeys[0]?.value ?? null);
    let serverRole = $state<ListboxValue>('both');
    // svelte-ignore state_referenced_locally
    let scanImages = $state<ListboxValue>(manual.defaults.scanImages);
    let errors = $state<Record<string, string>>({});
    let submitting = $state(false);
    let menuOpen = $state(false);
    let manualKeyOpen = $state(false);

    // x-transition.origin.top.right: scale 95% and fade, 150 ms in, 75 ms out.
    const easing = cubicBezier(0.4, 0, 0.2, 1);
    function menuTransition(_node: Element, { duration }: { duration: number }) {
        return { duration, easing, css: (t: number) => `opacity: ${t}; transform: scale(${0.95 + 0.05 * t}); transform-origin: top right;` };
    }

    // handlePrivateKeyCreated(): the new list, the new key selected, and no private key error.
    function keyCreated(answer: PrivateKeysAnswer): void {
        privateKeys = answer.privateKeys;
        privateKeyId = answer.selectedId;
        const { private_key_id: _removed, ...others } = errors;
        errors = others;
    }

    async function generate(type: 'ed25519' | 'rsa' | 'mldsa44-ed25519'): Promise<void> {
        menuOpen = false;
        const answer = await requestCreate<Partial<PrivateKeysAnswer>>(manual.urls.privateKeyGenerate, { data: { type } });
        if (answer?.privateKeys && answer.selectedId !== undefined) {
            keyCreated({ privateKeys: answer.privateKeys, selectedId: answer.selectedId });
        }
    }

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (submitting) {
            return;
        }
        submitting = true;
        const sent = { ...fields };
        const answer = await requestCreate<{ ip?: string }>(manual.urls.store, {
            data: {
                ...sent,
                private_key_id: privateKeyId,
                server_role: serverRole,
                scan_images: scanImages,
            },
        });
        submitting = false;
        if (!answer) {
            return;
        }
        synced = { ...sent };
        errors = answer.errors ?? {};
        // ByIp::submit() stores the normalized address before it checks the endpoint.
        if (answer.ip !== undefined) {
            fields.ip = synced.ip = answer.ip;
        }
    }
</script>

<div class="w-full">
    <form onsubmit={submit}>
        <SettingsSection title="Connect a server"
            description="Add an existing Linux server using its SSH connection details.">
            {#snippet actions()}
                <button type="submit"
                    class="button button-highlighted">
                    Continue
                    <Reicon name="arrow-right" class="size-3.5" />
                </button>
            {/snippet}

            <div class="mb-5">
                <Input id="ip" label="IP address or domain" required bind:value={fields.ip} dirty={fields.ip !== synced.ip} error={errors.ip}
                    helper="For example 127.0.0.1 or server.example.com." />
            </div>

            <div class="mb-5">
                <div class="flex items-end gap-3">
                    <div class="min-w-0 flex-1">
                        <Listbox id="private_key_id" label="Private key" bind:value={privateKeyId} error={errors.private_key_id}
                            placeholder="Select a private key" options={privateKeys} />
                    </div>
                    {#if manual.canCreatePrivateKey}
                        <div class="relative shrink-0" use:clickOutside={() => (menuOpen = false)}>
                            <button type="button" class="button" onclick={() => (menuOpen = !menuOpen)}
                                aria-haspopup="menu" aria-expanded={menuOpen}>
                                <Reicon name="plus" class="size-3.5" />
                                New key
                                <Reicon name="chevron-down" class="size-3 opacity-55" />
                            </button>
                            {#if menuOpen}
                                <div role="menu" in:menuTransition={{ duration: 150 }} out:menuTransition={{ duration: 75 }}
                                    class="listbox-panel left-auto! right-0! z-[90]! w-64! min-w-64!">
                                    <button type="button" class="listbox-option justify-start! gap-2.5!"
                                        onclick={() => generate('ed25519')} role="menuitem">
                                        <Reicon name="keys" class="size-3.5 shrink-0 opacity-70" />
                                        Generate ED25519
                                    </button>
                                    <button type="button" class="listbox-option justify-start! gap-2.5!"
                                        onclick={() => generate('rsa')} role="menuitem">
                                        <Reicon name="keys" class="size-3.5 shrink-0 opacity-70" />
                                        Generate RSA
                                    </button>
                                    <button type="button" class="listbox-option justify-start! gap-2.5!"
                                        onclick={() => generate('mldsa44-ed25519')} role="menuitem">
                                        <Reicon name="keys" class="size-3.5 shrink-0 opacity-70" />
                                        Generate ML-DSA
                                        <span class="ml-auto text-xs text-neutral-500 dark:text-fg-dim">post quantum</span>
                                    </button>
                                    <button type="button" onclick={() => { menuOpen = false; manualKeyOpen = true; }}
                                        class="listbox-option justify-start! gap-2.5!" role="menuitem">
                                        <Reicon name="plus" class="size-3.5 shrink-0 opacity-70" />
                                        Add manually
                                    </button>
                                </div>
                            {/if}
                        </div>
                    {/if}
                </div>
            </div>

            <div class="grid gap-4 border-t border-neutral-200 pt-4 lg:grid-cols-2 dark:border-white/[0.08]">
                <Input id="name" label="Name" required bind:value={fields.name} dirty={fields.name !== synced.name} error={errors.name} />
                <Input id="description" label="Description" bind:value={fields.description} dirty={fields.description !== synced.description} error={errors.description} />
            </div>

            <Collapsible class="mt-5 border-t border-neutral-200 pt-4 dark:border-white/[0.08]"
                contentClass="flex flex-col gap-4">
                <div class="grid gap-4 lg:grid-cols-2">
                    <Input id="user" label="User" required bind:value={fields.user} dirty={fields.user !== synced.user} error={errors.user}
                        helper="Non-root SSH users are experimental." />
                    <Input type="number" id="port" label="Port" required bind:value={fields.port}
                        dirty={String(fields.port) !== String(synced.port)} error={errors.port} />
                </div>
                <Listbox id="server_role" bind:value={serverRole} error={errors.server_role}
                    helper="Choose whether this server runs deployments, application builds, or both. GitHub Actions runners need the Builds only or the Deployments and builds role."
                    label="Server role" options={[
                        { value: 'deployment', label: 'Deployments only', description: 'Runs your resources. Images are built on a build server.' },
                        { value: 'build', label: 'Builds only', description: 'The only role that builds images for other servers. Can also run GitHub Actions runners.' },
                        { value: 'both', label: 'Deployments and builds', description: 'Builds and runs only the resources on this server. Not used as a build server for other servers. Can also run GitHub Actions runners.' },
                    ]} />
            </Collapsible>
        </SettingsSection>
        <ImageScanningSection bind:value={scanImages} />
    </form>

    {#if manual.canCreatePrivateKey}
        <PrivateKeyCreateModal title="Add Private Key Manually" teamId={manual.teamId} urls={manual.urls}
            bind:open={manualKeyOpen} oncreated={keyCreated} />
    {/if}
</div>
