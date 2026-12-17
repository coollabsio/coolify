<script lang="ts" module>
    export type CloudProvider = 'hetzner' | 'digitalocean' | 'vultr' | 'hostinger';
</script>

<script lang="ts">
    // livewire/security/cloud-provider-token-form.blade.php with a locked provider (:provider="$provider"): the
    // "+ Add" form of the server Cloud Token page. The controller answers with the page: field errors show below
    // their field (Livewire validate()), a rejected token is an error toast, and an added token closes the dialog
    // (`tokenAdded` flash, like the Livewire close-modal event).
    import { useForm } from '@inertiajs/svelte';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';

    let { url, teamId, provider: lockedProvider, providerLocked = true, onadded }: {
        url: string;
        teamId: number | null;
        /** The provider of the token; with `providerLocked` false, the first choice of the Provider listbox. */
        provider: CloudProvider;
        /** false: the Provider listbox of the Keys & Tokens page (Blade: no :provider), and the form sends `provider`. */
        providerLocked?: boolean;
        onadded?: () => void;
    } = $props();

    // svelte-ignore state_referenced_locally
    let selectedProvider = $state<CloudProvider>(lockedProvider);
    const provider = $derived(providerLocked ? lockedProvider : selectedProvider);

    const providerName = $derived(provider === 'digitalocean' ? 'DigitalOcean' : provider.charAt(0).toUpperCase() + provider.slice(1));
    const providerConsoleUrl = $derived(
        {
            hetzner: 'https://console.hetzner.com/projects',
            vultr: 'https://console.vultr.com/user/apiaccess/',
            hostinger: 'https://hpanel.hostinger.com/profile/api',
            digitalocean: 'https://cloud.digitalocean.com/account/api/tokens',
        }[provider],
    );

    const form = useForm({ name: '', token: '', description: '' });
    // The values that Livewire last received, for wire:dirty.
    let synced = $state({ name: '', token: '', description: '' });

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        form.transform((data) => (providerLocked ? { ...data, teamId } : { ...data, provider, teamId })).post(url, {
            preserveScroll: true,
            preserveState: true,
            onSuccess: (page) => {
                if ((page as { flash?: Record<string, unknown> }).flash?.tokenAdded) {
                    // Livewire reset(['token', 'name', 'description']).
                    form.reset();
                    form.clearErrors();
                    onadded?.();
                }
            },
            onFinish: () => {
                synced = { name: form.name, token: form.token, description: form.description };
            },
        });
    }
</script>

<div class="w-full">
    <form class="application-settings-form flex w-full flex-col gap-4" onsubmit={submit}>
        {#if !providerLocked}
            <Listbox required id="provider" label="Provider" bind:value={selectedProvider} error={(form.errors as Record<string, string | undefined>).provider} options={[
                { value: 'hetzner', label: 'Hetzner' },
                { value: 'digitalocean', label: 'DigitalOcean' },
                { value: 'vultr', label: 'Vultr' },
                { value: 'hostinger', label: 'Hostinger' },
            ]} />
        {:else}
            <!-- The locked provider (Blade: <input type="hidden" wire:model="provider">). Being the first input, it also
                 takes the first-field focus of the dialog, so no visible field is focused when the dialog opens. -->
            <input type="hidden" name="provider" value={provider} />
        {/if}
        <div
            class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-dim">
            Create the token in the
            <a href={providerConsoleUrl}
                target="_blank" class="font-medium text-coollabs hover:underline dark:text-brand-light">
                <span>{providerName + ' console'}</span>{' '}
            </a>.
        </div>

        <div class="grid gap-4 lg:grid-cols-2">
            <Input required id="name" label="Token name" placeholder={`Production ${providerName} token`}
                bind:value={form.name} dirty={form.name !== synced.name} error={form.errors.name} />
            <Input required type="password" id="token" label="API token" placeholder="Paste the provider token"
                bind:value={form.token} dirty={form.token !== synced.token} error={form.errors.token} />
            <div class="lg:col-span-2">
                <Textarea id="description" label="Description" rows={3} placeholder="Optional notes about where this token is used"
                    bind:value={form.description} dirty={form.description !== synced.description} error={form.errors.description} />
            </div>
        </div>

        <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
            <Button type="submit" class="button-highlighted" loading={form.processing}>
                Validate and add
            </Button>
        </div>
    </form>
</div>
