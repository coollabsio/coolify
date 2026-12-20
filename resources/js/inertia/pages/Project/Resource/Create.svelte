<script lang="ts">
    // livewire/project/resource/create.blade.php (Livewire\Project\Resource\Create; App\Http\Controllers\Web\Project\
    // ResourceCreateController): the resource picker, the confirmation of a database or one-click service, or the
    // form of the chosen application type.
    import DeployKey from '@/components/resource-create/DeployKey.svelte';
    import DockerCompose from '@/components/resource-create/DockerCompose.svelte';
    import DockerImage from '@/components/resource-create/DockerImage.svelte';
    import GithubApp from '@/components/resource-create/GithubApp.svelte';
    import GitProviderApp from '@/components/resource-create/GitProviderApp.svelte';
    import Pending, { type PendingProps } from '@/components/resource-create/Pending.svelte';
    import PublicRepository from '@/components/resource-create/PublicRepository.svelte';
    import type { RepositoryUrlHelperProps } from '@/components/resource-create/RepositoryUrlHelper.svelte';
    import Select, { type Catalog, type SelectProps } from '@/components/resource-create/Select.svelte';
    import SimpleDockerfile from '@/components/resource-create/SimpleDockerfile.svelte';
    import StaticArchive from '@/components/resource-create/StaticArchive.svelte';

    let props: {
        mode: string;
        urls: Record<string, string>;
        texts: { repositoryUrlHelper: RepositoryUrlHelperProps; nixpacksDeprecated: string };
        pending?: PendingProps;
        select?: SelectProps;
        catalog?: Catalog;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any
        flow?: any;
    } = $props();
</script>

<div>
    {#if props.mode === 'pending' && props.pending}
        <Pending pending={props.pending} storeUrl={props.urls.store} />
    {:else if props.mode === 'public'}
        <PublicRepository flow={props.flow} urls={props.urls} texts={props.texts} />
    {:else if props.mode === 'private-gh-app'}
        <GithubApp flow={props.flow} urls={props.urls} texts={props.texts} />
    {:else if props.mode === 'private-gitlab-app'}
        <GitProviderApp provider="gitlab" flow={props.flow} urls={props.urls} texts={props.texts} />
    {:else if props.mode === 'private-gitea-app'}
        <GitProviderApp provider="gitea" flow={props.flow} urls={props.urls} texts={props.texts} />
    {:else if props.mode === 'private-deploy-key'}
        <DeployKey flow={props.flow} urls={props.urls} texts={props.texts} />
    {:else if props.mode === 'dockerfile'}
        <SimpleDockerfile flow={props.flow} urls={props.urls} />
    {:else if props.mode === 'docker-compose-empty'}
        <DockerCompose flow={props.flow} urls={props.urls} />
    {:else if props.mode === 'docker-image'}
        <DockerImage urls={props.urls} />
    {:else if props.mode === 'static-archive'}
        <StaticArchive flow={props.flow} urls={props.urls} />
    {:else if props.select}
        <Select select={props.select} catalog={props.catalog} urls={props.urls} />
    {/if}
</div>
