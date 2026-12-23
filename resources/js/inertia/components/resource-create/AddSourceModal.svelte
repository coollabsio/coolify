<script lang="ts" module>
    import type { CreateSourceFormProps } from '@/components/source/CreateSourceForm.svelte';

    /** The create form of the provider (Web\Source\SourceController::createForms()). */
    export type CreateSourceProps = { teamId: number; form: CreateSourceFormProps };
</script>

<script lang="ts">
    // The "+ Add GitHub App" (GitLab, Gitea / Forgejo) modal of the private repository forms, which embeds
    // livewire:source.{github,gitlab,gitea}.create. Like Livewire, a created source opens its page to finish the setup.
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import CreateSourceForm from '@/components/source/CreateSourceForm.svelte';

    let { provider, sourcesUrl, createSource = null }: { provider: 'github' | 'gitlab' | 'gitea'; sourcesUrl: string; createSource?: CreateSourceProps | null } = $props();

    const name = $derived({ github: 'GitHub App', gitlab: 'GitLab App', gitea: 'Gitea / Forgejo App' }[provider]);
</script>

<ModalInput buttonTitle="+ Add {name}" title="New {name}" closeOutside={false}>
    {#if createSource}
        <CreateSourceForm {provider} teamId={createSource.teamId} form={createSource.form} />
    {:else}
        <div class="flex flex-col gap-3 text-[13px]">
            <p>Create the {name} on the Sources page, then come back to this page.</p>
            <AppLink class="button w-fit" href={sourcesUrl}>Open Sources</AppLink>
        </div>
    {/if}
</ModalInput>
