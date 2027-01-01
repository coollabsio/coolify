<script lang="ts">
    // livewire/project/new/gitlab-private-repository.blade.php and gitea-private-repository.blade.php
    // (Livewire\Project\New\GitlabPrivateRepository and GiteaPrivateRepository).
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import LoadingOnButton from '@/components/ui/LoadingOnButton.svelte';
    import { openPage, pageDestination, post } from './api';
    import AddSourceModal, { type CreateSourceProps } from './AddSourceModal.svelte';
    import BaseDirectory from './BaseDirectory.svelte';
    import BuildGrid from './BuildGrid.svelte';
    import BuildSubmitButton from './BuildSubmitButton.svelte';
    import FileSelectors from './FileSelectors.svelte';
    import SmartScan from './SmartScan.svelte';
    import GitIcon from './GitIcon.svelte';
    import { RepositoryForm } from './repositoryForm.svelte';

    type AppOption = { id: number; name: string; htmlUrl: string | null };
    type Repository = { id: number; name: string; full_name: string | null; path_with_namespace: string | null; default_branch: string | null };

    let { provider, flow, urls, texts }: {
        provider: 'gitlab' | 'gitea';
        flow: { apps: AppOption[]; sourcesUrl: string; createSource?: CreateSourceProps | null };
        urls: Record<string, string>;
        texts: { nixpacksDeprecated: string };
    } = $props();

    const gitea = $derived(provider === 'gitea');
    const label = $derived(gitea ? 'Gitea / Forgejo' : 'GitLab');
    // svelte-ignore state_referenced_locally (the endpoints do not change)
    const form = new RepositoryForm({
        scan: urls.scan,
        configPlan: urls.configPlan,
        configCreate: urls.configCreate,
        fields: () => ({ flow: 'private-gitlab-app', gitlab_app_id: appId, repository: selectedRepositoryPath, git_branch: selectedBranch }),
    });
    let step = $state<'apps' | 'repository'>('apps');
    let appId = $state<number | null>(null);
    let repositories = $state<Repository[]>([]);
    let selectedProjectId = $state<number | null>(null);
    let selectedRepositoryPath = $state('');
    let branches = $state<string[]>([]);
    let selectedBranch = $state('main');
    let loadingAppId = $state<number | null>(null);
    let loadingBranches = $state(false);
    let submitting = $state(false);

    const pathOf = (repository: Repository | undefined): string | null => (repository ? (gitea ? repository.full_name : repository.path_with_namespace) : null);

    // loadRepositories()
    async function loadRepositories(id: number): Promise<void> {
        if (loadingAppId !== null) return;
        loadingAppId = id;
        repositories = [];
        branches = [];
        appId = id;
        const answer = await post<{ repositories?: Repository[] }>(urls.repositories, { provider, app_id: id });
        loadingAppId = null;
        if (!answer.repositories) return;
        repositories = answer.repositories;
        if (repositories.length > 0) {
            selectedProjectId = repositories[0].id;
            selectedRepositoryPath = pathOf(repositories[0]) ?? '';
        }
        step = 'repository';
    }

    // loadBranches()
    async function loadBranches(): Promise<void> {
        if (appId === null || loadingBranches) return;
        const repository = repositories.find((item) => item.id === selectedProjectId);
        selectedRepositoryPath = pathOf(repository) ?? selectedRepositoryPath;
        branches = [];
        loadingBranches = true;
        const answer = await post<{ branches?: string[]; selected?: string }>(urls.branches, {
            provider,
            app_id: appId,
            repository_id: selectedProjectId,
            path: selectedRepositoryPath,
            default_branch: repository?.default_branch ?? 'main',
        });
        loadingBranches = false;
        if (!answer.branches) return;
        branches = answer.branches;
        selectedBranch = answer.selected ?? 'main';
        if (!gitea && branches.length > 0) await form.scan();
    }

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (form.usesConfigFile) {
            await form.previewConfigFile();
            return;
        }
        if (submitting) return;
        submitting = true;
        const answer = await post(urls.storeApplication, {
            flow: gitea ? 'private-gitea-app' : 'private-gitlab-app',
            app_id: appId,
            repository_id: selectedProjectId,
            path: selectedRepositoryPath,
            git_branch: selectedBranch,
            destination: pageDestination(),
            ...form.payload('is_static'),
        });
        if (answer.redirect) {
            openPage(answer.redirect);
            return;
        }
        submitting = false;
    }
</script>

<div class="mt-8 flex w-full max-w-none flex-col gap-6 lg:mt-3">
    {#if flow.apps.length === 0}
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>{label} App</h2>
                    <p>Connect a {label} App before selecting a private repository.</p>
                </div>
            </div>
            <div class="application-settings-section-body">
                <Empty title="No {label} Apps" description="Create an app to grant Coolify access to selected repositories." iconName="sources">
                    <AddSourceModal {provider} sourcesUrl={flow.sourcesUrl} createSource={flow.createSource ?? null} />
                </Empty>
            </div>
        </section>
    {:else if step === 'apps'}
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Choose {label} App</h2>
                    <p>{gitea ? 'Select the Gitea / Forgejo App that can access the repository you want to deploy.' : 'Select the installation that can access the repository you want to deploy.'}</p>
                </div>
                <AddSourceModal {provider} sourcesUrl={flow.sourcesUrl} createSource={flow.createSource ?? null} />
            </div>
            <div class="application-settings-section-body p-0!">
                {#each flow.apps as item (item.id)}
                    <button type="button"
                        class="group flex w-full items-center gap-3 border-b border-neutral-200 px-4 py-3 text-left transition-colors last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.06] dark:hover:bg-white/[0.025]"
                        disabled={loadingAppId === item.id}
                        onclick={() => loadRepositories(item.id)}>
                        <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                            <!-- x-git-icon merges its default "w-6 h-6" with the class; w-6/h-6 win over size-4. -->
                            <GitIcon {provider} class="w-6 h-6 size-4" />
                        </div>
                        <div class="min-w-0 flex-1">
                            <div class="truncate text-sm font-semibold text-black dark:text-fg">
                                {item.name}
                            </div>
                            <p class="mt-0.5 truncate text-xs text-neutral-500 dark:text-fg-dim">
                                {item.htmlUrl ?? ''}
                            </p>
                        </div>
                        {#if loadingAppId === item.id}
                            <Loading />
                        {/if}
                    </button>
                {/each}
            </div>
        </section>
    {:else if step === 'repository'}
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Choose repository</h2>
                    <p>Search repositories available through the selected {label} App.</p>
                </div>
                {#if appId}
                    <Button onclick={() => appId && loadRepositories(appId)} loading={loadingAppId !== null}>
                        Refresh
                    </Button>
                {/if}
            </div>
            <div class="application-settings-section-body">
                {#if repositories.length > 0}
                    <div class="flex items-end gap-2">
                        <Listbox id="selected_project_id" label="Repository" searchable
                            placeholder="Select a repository" searchPlaceholder="Search repositories…"
                            value={selectedProjectId}
                            options={repositories.map((repository) => ({ value: repository.id, label: pathOf(repository) ?? '' }))}
                            onchange={(value) => {
                                selectedProjectId = Number(value);
                                return loadBranches();
                            }} />
                        <Button showLoadingIndicator={false} onclick={loadBranches}>
                            {#if loadingBranches}
                                <LoadingOnButton />
                            {/if}
                            Load repository
                        </Button>
                    </div>
                {:else}
                    <Empty size="sm" title="No repositories available"
                        description="Review this {label} App configuration and grant access to a repository." />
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
                        <BuildSubmitButton {form} {submitting} />
                    </div>
                    <div class="application-settings-section-body space-y-5">
                        {#if !gitea}
                            <SmartScan {form} onscan={() => form.scan()} />
                        {/if}
                        <BuildGrid {form} branchOnly={form.usesConfigFile} nixpacksDeprecated={texts.nixpacksDeprecated} giteaLabels={gitea}>
                            {#snippet branch()}
                                <Listbox id="selected_branch_name" label="Branch" required
                                    value={selectedBranch}
                                    options={branches.map((name) => ({ value: name, label: name }))}
                                    onchange={(value) => {
                                        selectedBranch = String(value);
                                    }} />
                            {/snippet}
                        </BuildGrid>

                        {#if !form.usesConfigFile}
                            {#if !gitea}
                                <FileSelectors {form} />
                            {/if}
                            <BaseDirectory {form} />
                        {/if}
                    </div>
                </section>
            </form>
        {/if}
    {/if}
</div>
