<script lang="ts" module>
    import type { ListboxOption, ListboxValue } from '@/components/ui/Listbox.svelte';

    export type ConnectionStep = {
        form: { name: string; ip: string; user: string; port: number | string; privateKeyId: number | null; coolifyUrl: string };
        privateKeys: ListboxOption[];
    };
</script>

<script lang="ts">
    // Step 1 of livewire/node/onboarding.blade.php: the SSH connection of the server.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import { sectionRequest } from '@/components/resource/section';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { toast } from '@/lib/toast';
    import OnboardingDetails from './OnboardingDetails.svelte';

    let { connection, privateKeysUrl, connectUrl }: { connection: ConnectionStep; privateKeysUrl: string; connectUrl: string } = $props();

    let form = $state(untrack(() => ({ ...connection.form })));
    let clean = $state.raw(untrack(() => ({ ...connection.form })));
    let privateKeyId = $state<ListboxValue>(untrack(() => connection.form.privateKeyId));
    let errors = $state<Record<string, string>>({});
    let connecting = $state(false);

    const isDirty = (field: keyof ConnectionStep['form']): boolean => String(form[field] ?? '') !== String(clean[field] ?? '');
    const firstError = $derived(Object.values(errors)[0]);

    async function connect(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (connecting) {
            return;
        }
        connecting = true;
        clean = { ...form };
        const answer = await sectionRequest<{ redirect?: string }>(connectUrl, { ...form, privateKeyId }, { reload: [] });
        errors = answer.errors;
        if (answer.body?.redirect) {
            router.visit(answer.body.redirect, { replace: true, onFinish: () => (connecting = false) });
            return;
        }
        connecting = false;
        if (firstError) {
            answer.body?.toasts?.forEach((item) => toast(item.type, item.title, item.description));
        }
    }
</script>

<form onsubmit={connect}>
    <SettingsSection title="Connect your server" helper="Use a fresh Linux server that Coolify can reach through SSH.">
        {#snippet actions()}
            <Button type="submit" isHighlighted disabled={connecting}>{connecting ? 'Checking connection...' : 'Connect'}</Button>
        {/snippet}
        <div class="grid gap-4 sm:grid-cols-2">
            <Input id="ip" label="IP address" placeholder="203.0.113.10" required bind:value={form.ip} dirty={isDirty('ip')} error={errors.ip} />
            <Input id="name" label="Server name" required bind:value={form.name} dirty={isDirty('name')} error={errors.name} />
            <div class="sm:col-span-2">
                <Listbox id="privateKeyId" label="SSH private key" required placeholder="Select a private key" options={connection.privateKeys}
                    bind:value={privateKeyId} error={errors.privateKeyId} />
                {#if connection.privateKeys.length === 0}
                    <AppLink href={privateKeysUrl} class="mt-2 inline-block text-[12px]">Add an SSH private key</AppLink>
                {/if}
            </div>
        </div>
        <OnboardingDetails summary="Advanced connection settings" class="mt-4">
            <div class="grid gap-4 border-t border-neutral-200 p-3 dark:border-white/[0.08] sm:grid-cols-2">
                <Input id="user" label="SSH user" required bind:value={form.user} dirty={isDirty('user')} error={errors.user} />
                <Input id="port" type="number" label="SSH port" required bind:value={form.port} dirty={isDirty('port')} error={errors.port} />
                <div class="sm:col-span-2">
                    <Input id="coolifyUrl" label="Coolify callback URL" helper="The server uses this URL to connect to Coolify." required
                        bind:value={form.coolifyUrl} dirty={isDirty('coolifyUrl')} error={errors.coolifyUrl} />
                </div>
            </div>
        </OnboardingDetails>
        {#if firstError}
            <div role="alert" class="mt-3 rounded-lg border border-red-500/20 bg-red-500/10 p-3 text-[12px] text-red-700 dark:text-red-300">{firstError}</div>
        {/if}
    </SettingsSection>
</form>
