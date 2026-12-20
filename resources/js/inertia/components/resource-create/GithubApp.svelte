<script lang="ts">
    // livewire/project/new/github-private-repository.blade.php (Livewire\Project\New\GithubPrivateRepository).
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import LoadingOnButton from '@/components/ui/LoadingOnButton.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { openPage, pageDestination, post } from './api';
    import AddSourceModal, { type CreateSourceProps } from './AddSourceModal.svelte';
    import BaseDirectory from './BaseDirectory.svelte';
    import BuildGrid from './BuildGrid.svelte';
    import FileSelectors from './FileSelectors.svelte';
    import BuildSubmitButton from './BuildSubmitButton.svelte';
    import { RepositoryForm } from './repositoryForm.svelte';
    import SmartScan from './SmartScan.svelte';

    type GithubAppOption = { id: number; name: string; htmlUrl: string; accountName: string | null; installationUrl: string };
    type Repository = { id: number; name: string; full_name: string | null; owner: string | null; default_branch: string | null };

    let { flow, urls, texts }: {
        flow: { apps: GithubAppOption[]; sourcesUrl: string; createSource?: CreateSourceProps | null };
        urls: Record<string, string>;
        texts: { nixpacksDeprecated: string };
    } = $props();

    // svelte-ignore state_referenced_locally (the endpoints do not change)
    const form = new RepositoryForm({
        scan: urls.scan,
        configPlan: urls.configPlan,
        configCreate: urls.configCreate,
        fields: () => ({ flow: 'private-gh-app', github_app_id: app?.id, owner, repository: repositoryName, git_branch: selectedBranch }),
    });
    let step = $state<'github_apps' | 'repository'>('github_apps');
    let app = $state<GithubAppOption | null>(null);
    let repositories = $state<Repository[]>([]);
    let selectedRepositoryId = $state<number | null>(null);
    let branches = $state<string[]>([]);
    let selectedBranch = $state('main');
    let loadingAppId = $state<number | null>(null);
    let loadingBranches = $state(false);
    let submitting = $state(false);
    let repositoryError = $state<string | undefined>();
    let owner = '';
    let repositoryName = '';

    // loadRepositories()
    async function loadRepositories(appId: number): Promise<void> {
        if (loadingAppId !== null) return;
        loadingAppId = appId;
        branches = [];
        const answer = await post<{ repositories?: Repository[] }>(urls.repositories, { provider: 'github', app_id: appId });
        loadingAppId = null;
        if (!answer.repositories) {
            repositories = [];
            return;
        }
        app = flow.apps.find((item) => item.id === appId) ?? null;
        repositories = answer.repositories;
        if (repositories.length > 0) {
            selectedRepositoryId = repositories[0].id;
        }
        step = 'repository';
    }

    // loadBranches(). The Smart Scan runs in its own request, so the branch shows at once and the scan shows its loading state.
    async function loadBranches(): Promise<void> {
        if (!app || loadingBranches) return;
        const repository = repositories.find((item) => item.id === selectedRepositoryId);
        repositoryError = undefined;
        loadingBranches = true;
        const answer = await post<{ branches?: string[]; selected?: string }>(urls.branches, {
            provider: 'github',
            app_id: app.id,
            repository_id: selectedRepositoryId,
            owner: repository?.owner ?? null,
            repository: repository?.name ?? null,
            default_branch: repository?.default_branch ?? 'main',
            base_directory: form.base_directory,
            destination: pageDestination(),
        });
        loadingBranches = false;
        if (answer.errors?.selected_repository_id) {
            repositoryError = answer.errors.selected_repository_id[0];
        }
        if (!answer.branches) {
            branches = [];
            return;
        }
        owner = repository?.owner ?? '';
        repositoryName = repository?.name ?? '';
        branches = answer.branches;
        selectedBranch = answer.selected ?? 'main';
        await scan();
    }

    async function scan(): Promise<void> {
        if (!app) return;
        await form.scan();
    }

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (form.usesConfigFile) {
            await form.previewConfigFile();
            return;
        }
        if (!app || submitting) return;
        submitting = true;
        const answer = await post(urls.storeApplication, {
            flow: 'private-gh-app',
            app_id: app.id,
            repository_id: selectedRepositoryId,
            owner,
            repository: repositoryName,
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
                    <h2>GitHub App</h2>
                    <p>Connect a GitHub App before selecting a private repository.</p>
                </div>
            </div>
            <Empty title="No GitHub Apps" description="Create an app to grant Coolify access to selected repositories." iconName="sources">
                <AddSourceModal provider="github" sourcesUrl={flow.sourcesUrl} createSource={flow.createSource ?? null} />
            </Empty>
        </section>
    {:else if step === 'github_apps'}
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Choose GitHub App</h2>
                    <p>Select the installation that can access the repository you want to deploy.</p>
                </div>
                <AddSourceModal provider="github" sourcesUrl={flow.sourcesUrl} createSource={flow.createSource ?? null} />
            </div>
            <div class="application-settings-section-body p-0!">
                {#each flow.apps as ghapp (ghapp.id)}
                    <button type="button"
                        class={['group relative flex w-full items-center gap-3 border-b border-neutral-200 px-4 py-3 text-left transition-colors last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.06] dark:hover:bg-white/[0.025]', loadingAppId === ghapp.id && 'coolbox-loading']}
                        disabled={loadingAppId === ghapp.id}
                        onclick={() => loadRepositories(ghapp.id)}>
                        <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                            <Reicon name="sources" />
                        </div>
                        <div class="min-w-0 flex-1">
                            <div class="truncate text-sm font-semibold text-black dark:text-fg">
                                {ghapp.name}
                            </div>
                            <p class="mt-0.5 truncate text-xs text-neutral-500 dark:text-fg-dim">
                                {ghapp.htmlUrl}{ghapp.accountName ? ' · ' + ghapp.accountName : ''}
                            </p>
                        </div>
                    </button>
                {/each}
            </div>
        </section>
    {:else if step === 'repository' && app}
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Choose repository</h2>
                    <p>Search repositories available through {app.name}.</p>
                </div>
                <div class="flex items-center gap-2">
                    <Button onclick={() => app && loadRepositories(app.id)} loading={loadingAppId !== null}>
                        Refresh
                    </Button>
                    <a target="_blank" class="button" href={app.installationUrl}>
                        GitHub access
                        <Reicon name="arrow-right" class="size-3.5 -rotate-45" />
                    </a>
                </div>
            </div>
            <div class="application-settings-section-body">
                {#if repositories.length > 0}
                    <div class="flex items-end gap-2">
                        <Listbox searchable id="selected_repository_id" label="Repository" required
                            searchPlaceholder="Search repositories…" error={repositoryError}
                            value={selectedRepositoryId}
                            options={repositories.map((repository) => ({ value: repository.id, label: repository.full_name ?? repository.name }))}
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
                        description="Review this GitHub App installation and grant access to a repository." />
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
                        <SmartScan {form} onscan={scan} />

                        <BuildGrid {form} nixpacksDeprecated={texts.nixpacksDeprecated} branchOnly={form.usesConfigFile}>
                            {#snippet branch()}
                                <Listbox searchable id="selected_branch_name" label="Branch" required
                                    searchPlaceholder="Search branches…"
                                    value={selectedBranch}
                                    options={branches.map((name) => ({ value: name, label: name }))}
                                    onchange={(value) => {
                                        selectedBranch = String(value);
                                    }} />
                            {/snippet}
                        </BuildGrid>

                        {#if !form.usesConfigFile}
                            <FileSelectors {form} />
                            <BaseDirectory {form} />
                        {/if}
                    </div>
                </section>
            </form>
        {/if}
    {/if}
</div>
