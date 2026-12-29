<script lang="ts">
    // livewire/project/new/cluster-github-private-repository.blade.php and cluster-git-app-private-repository.blade.php
    // (Livewire\Project\New\ClusterGithubPrivateRepository and ClusterGitAppPrivateRepository).
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import LoadingOnButton from '@/components/ui/LoadingOnButton.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import AddSourceModal, { type CreateSourceProps } from './AddSourceModal.svelte';
    import { openPage, post } from './api';
    import { firstErrors } from '@/lib/http';
    import ClusterBuildFields from './ClusterBuildFields.svelte';
    import ClusterDeploymentTarget from './ClusterDeploymentTarget.svelte';
    import type { ClusterGitFlow } from './clusterForm';

    type SourceOption = { id: number; name: string; htmlUrl: string };
    /** `owner` only for GitHub, `path` only for GitLab and Gitea. */
    type Repository = { id: number; label: string; name: string; owner?: string; path?: string; default_branch: string | null };

    let { provider, flow, urls }: {
        provider: 'github' | 'gitlab' | 'gitea';
        flow: ClusterGitFlow & { sources: SourceOption[]; httpSourceCount: number; sourceLabel: string; sourcesUrl: string; createSource: CreateSourceProps };
        urls: Record<string, string>;
    } = $props();

    const github = $derived(provider === 'github');
    const flowType = $derived(github ? 'private-gh-app' : `private-${provider}-app`);
    let source = $state<SourceOption | null>(null);
    let accessUrl = $state('');
    let repositories = $state<Repository[]>([]);
    let selectedRepositoryId = $state<number | null>(null);
    /** The repository whose branches are loaded; the submit uses it. */
    let repository = $state<Repository | null>(null);
    let branches = $state<string[]>([]);
    let selectedBranch = $state('main');
    // svelte-ignore state_referenced_locally (the values of mount())
    let deploymentTarget = $state(flow.deploymentTarget);
    // svelte-ignore state_referenced_locally
    let build = $state({ ...flow.defaults });
    let errors = $state<Record<string, string>>({});
    let loadingSourceId = $state<number | null>(null);
    let loadingBranches = $state(false);
    let submitting = $state(false);

    // loadRepositories()
    async function loadRepositories(chosen: SourceOption): Promise<void> {
        if (loadingSourceId !== null) return;
        loadingSourceId = chosen.id;
        const answer = await post<{ repositories?: Repository[]; accessUrl?: string }>(urls.clusterRepositories, { flow: flowType, source_id: chosen.id });
        loadingSourceId = null;
        branches = [];
        repositories = answer.repositories ?? [];
        if (!answer.repositories) return;
        accessUrl = answer.accessUrl ?? '';
        selectedRepositoryId = repositories[0]?.id ?? null;
        source = chosen;
    }

    // loadBranches()
    async function loadBranches(): Promise<void> {
        const chosen = repositories.find((item) => item.id === selectedRepositoryId);
        if (!source || !chosen || loadingBranches) return;
        loadingBranches = true;
        const answer = await post<{ branches?: string[]; selected?: string }>(urls.clusterBranches, {
            flow: flowType,
            source_id: source.id,
            repository_id: chosen.id,
            owner: chosen.owner,
            repository: github ? chosen.name : undefined,
            path: chosen.path,
            default_branch: chosen.default_branch,
        });
        loadingBranches = false;
        repository = chosen;
        branches = answer.branches ?? [];
        if (answer.branches) {
            selectedBranch = answer.selected ?? 'main';
        }
    }

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (submitting || !source || !repository) return;
        submitting = true;
        const answer = await post(urls.storeClusterApplication, {
            flow: flowType,
            source_id: source.id,
            selected_repository_owner: repository.owner,
            selected_repository_repo: repository.name,
            selected_repository_path: repository.path,
            selected_branch_name: selectedBranch,
            deploymentTarget,
            ...build,
        });
        if (answer.redirect) {
            openPage(answer.redirect);
            return;
        }
        errors = firstErrors(answer.errors);
        submitting = false;
    }
</script>

{#snippet addSource()}
    <AddSourceModal {provider} sourcesUrl={flow.sourcesUrl} createSource={flow.createSource} />
{/snippet}

<div class="mt-8 flex w-full max-w-none flex-col gap-6 lg:mt-3">
    {#if flow.httpSourceCount > 0 && !source}
        <p class="text-xs text-neutral-500 dark:text-fg-dim">Cluster builds need an https:// source URL, so {flow.httpSourceCount} {flow.httpSourceCount === 1 ? 'source' : 'sources'} with an http:// URL {flow.httpSourceCount === 1 ? 'is' : 'are'} not listed.</p>
    {/if}
    {#if flow.sources.length === 0}
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>{flow.sourceLabel}</h2>
                    <p>Connect a {flow.sourceLabel} before selecting a private repository.</p>
                </div>
            </div>
            <Empty title={github ? 'No GitHub Apps' : `No ${flow.sourceLabel}`} iconName="sources"
                description={github ? 'Create an app to grant Coolify access to selected repositories.' : 'Connect an app to grant Coolify access to your repositories.'}>
                {@render addSource()}
            </Empty>
        </section>
    {:else if !source}
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Choose {flow.sourceLabel}</h2>
                    <p>{github ? 'Select the installation that can access the repository you want to deploy.' : 'Select the source that can access the repository you want to deploy.'}</p>
                </div>
                {#if github}
                    {@render addSource()}
                {/if}
            </div>
            <div class="application-settings-section-body p-0!">
                {#each flow.sources as item (item.id)}
                    <button type="button"
                        class={['group relative flex w-full items-center gap-3 border-b border-neutral-200 px-4 py-3 text-left transition-colors last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.06] dark:hover:bg-white/[0.025]', loadingSourceId === item.id && 'coolbox-loading']}
                        disabled={loadingSourceId === item.id}
                        onclick={() => loadRepositories(item)}>
                        <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                            <Reicon name="sources" />
                        </div>
                        <div class="min-w-0 flex-1">
                            <div class="truncate text-sm font-semibold text-black dark:text-fg">
                                {item.name}
                            </div>
                            <p class="mt-0.5 truncate text-xs text-neutral-500 dark:text-fg-dim">
                                {item.htmlUrl}
                            </p>
                        </div>
                    </button>
                {/each}
            </div>
        </section>
    {:else}
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Choose repository</h2>
                    <p>Search repositories available through {source.name}.</p>
                </div>
                <div class="flex items-center gap-2">
                    <Button onclick={() => source && loadRepositories(source)} loading={loadingSourceId !== null}>
                        Refresh
                    </Button>
                    {#if github}
                        <a target="_blank" class="button" href={accessUrl}>
                            GitHub access
                            <Reicon name="arrow-right" class="size-3.5 -rotate-45" />
                        </a>
                    {/if}
                </div>
            </div>
            <div class="application-settings-section-body">
                {#if repositories.length > 0}
                    <div class="flex items-end gap-2">
                        <Listbox searchable id="selected_repository_id" label="Repository" required
                            searchPlaceholder="Search repositories…" value={selectedRepositoryId}
                            options={repositories.map((item) => ({ value: item.id, label: item.label }))}
                            onchange={(value) => {
                                selectedRepositoryId = Number(value);
                                return loadBranches();
                            }} />
                        <Button showLoadingIndicator={false} onclick={loadBranches} disabled={loadingBranches}>
                            {#if loadingBranches}
                                <LoadingOnButton />
                            {/if}
                            Load repository
                        </Button>
                    </div>
                {:else}
                    <Empty size="sm" title="No repositories available"
                        description={github ? 'Review this GitHub App installation and grant access to a repository.' : 'The token of this source cannot read any repository.'} />
                {/if}
            </div>
        </section>

        {#if branches.length > 0}
            <form onsubmit={submit}>
                <section class="application-settings-section">
                    <div class="application-settings-section-header">
                        <div>
                            <h2>Build configuration</h2>
                            <p>Choose the branch and build strategy for this application.</p>
                        </div>
                        <Button type="submit" isHighlighted loading={submitting}>Continue</Button>
                    </div>
                    <div class="application-settings-section-body space-y-5">
                        <ClusterDeploymentTarget bind:value={deploymentTarget} options={flow.deploymentTargets} error={errors.deploymentTarget} />
                        <div class="grid gap-4 sm:grid-cols-2">
                            <Listbox searchable id="selected_branch_name" label="Branch" required
                                searchPlaceholder="Search branches…" bind:value={selectedBranch} error={errors.selected_branch_name}
                                options={branches.map((name) => ({ value: name, label: name }))} />
                            <Listbox id="build_pack" label="Build pack" required bind:value={build.build_pack} options={flow.buildPacks} error={errors.build_pack} />
                        </div>
                        <ClusterBuildFields bind:build {errors} {deploymentTarget} composeBuildPack={flow.composeBuildPack} />
                    </div>
                </section>
            </form>
        {/if}
    {/if}
</div>
