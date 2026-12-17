<script lang="ts">
    // The "+ Add GitHub App" (GitLab, Gitea / Forgejo) modal of the private repository forms, which embeds
    // livewire:source.{github,gitlab,gitea}.create.
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';

    let { provider, sourcesUrl, createSource = null }: { provider: 'github' | 'gitlab' | 'gitea'; sourcesUrl: string; createSource?: Record<string, unknown> | null } = $props();

    const name = $derived({ github: 'GitHub App', gitlab: 'GitLab App', gitea: 'Gitea / Forgejo App' }[provider]);
</script>

<ModalInput buttonTitle="+ Add {name}" title="New {name}" closeOutside={false}>
    <div class="flex flex-col gap-3 text-[13px]">
        <p>Create the {name} on the Sources page, then come back to this page.</p>
        <AppLink class="button w-fit" href={sourcesUrl}>Open Sources</AppLink>
    </div>
</ModalInput>
