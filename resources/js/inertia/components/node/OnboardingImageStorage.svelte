<script lang="ts" module>
    import type { ListboxOption, ListboxValue } from '@/components/ui/Listbox.svelte';

    export type ImageStorageChoice = { clusterName: string; credentials: ListboxOption[]; laterUrl: string };
</script>

<script lang="ts">
    // "Where the cluster stores images" of livewire/node/onboarding.blade.php: asked once, when the cluster gets its
    // second server.
    import { sectionRequest } from '@/components/resource/section';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';

    let { imageStorage: choice, saveUrl }: { imageStorage: ImageStorageChoice; saveUrl: string } = $props();

    let storage = $state<ListboxValue>('local');
    let repository = $state('');
    let cleanRepository = $state('');
    let credentialUuid = $state<ListboxValue>('');
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);

    const storageOptions = [
        { value: 'local', label: 'On the servers (recommended)', description: 'No setup. Each server copies an image from the server that has it, and only the missing layers move. An image is not available while the only server that has it is offline.' },
        { value: 'external', label: 'External registry', description: 'A registry of your team, for example GHCR, Docker Hub, or Harbor. It stays available when a server is offline.' },
    ];

    async function save(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (saving) {
            return;
        }
        saving = true;
        cleanRepository = repository;
        // The saved choice hides the form with the reload.
        ({ errors } = await sectionRequest(saveUrl, { imageStorage: storage, imageRepository: repository, imageRegistryCredentialUuid: credentialUuid }, { reload: ['installation'] }));
        saving = false;
    }
</script>

<form onsubmit={save} class="mt-6">
    <SettingsSection title="Where the cluster stores images"
        helper="{choice.clusterName} has more than one server now. By default, builds stay on the servers, and each server copies an image from the server that has it.">
        {#snippet badges()}<StatusBadge status="New option" type="neutral" />{/snippet}
        {#snippet actions()}
            <AppLink href={choice.laterUrl} class="button">Choose later</AppLink>
            <Button type="submit" isHighlighted loading={saving}>Save</Button>
        {/snippet}
        <div class="flex flex-col gap-4">
            <Listbox id="imageStorage" label="Storage" required options={storageOptions} bind:value={storage} error={errors.imageStorage} />
            {#if storage === 'external'}
                <div class="grid gap-4 lg:grid-cols-2">
                    <Input id="imageRepository" label="Repository" placeholder="ghcr.io/your-org/coolify-builds" bind:value={repository}
                        dirty={repository !== cleanRepository} error={errors.imageRepository}
                        helper="One repository for every application of the cluster. Each build gets the tag &lt;application&gt;-&lt;build&gt;." />
                    <Listbox id="imageRegistryCredentialUuid" label="Registry credential" options={choice.credentials} bind:value={credentialUuid}
                        error={errors.imageRegistryCredentialUuid}
                        helper="The login that pushes and pulls. It needs write access to the repository. Add one in Keys & Tokens, Registry Credentials." />
                </div>
            {/if}
            <p class="text-[12px] text-neutral-500 dark:text-fg-dim">With an external registry, deploy each Git application again, so that its image is in the registry.</p>
        </div>
    </SettingsSection>
</form>
