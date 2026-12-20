<script lang="ts">
    // livewire/project/new/public-git-repository.blade.php (Livewire\Project\New\PublicGitRepository).
    import { tick } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import RepositoryUrlHelper, { type RepositoryUrlHelperProps } from './RepositoryUrlHelper.svelte';
    import { openPage, pageDestination, post } from './api';
    import BaseDirectory from './BaseDirectory.svelte';
    import BuildGrid from './BuildGrid.svelte';
    import FileSelectors from './FileSelectors.svelte';
    import BuildSubmitButton from './BuildSubmitButton.svelte';
    import { RepositoryForm } from './repositoryForm.svelte';
    import SmartScan from './SmartScan.svelte';

    let { flow, urls, texts }: { flow: { repositoryUrl: string }; urls: Record<string, string>; texts: { repositoryUrlHelper: RepositoryUrlHelperProps; nixpacksDeprecated: string } } = $props();

    // svelte-ignore state_referenced_locally (the endpoints do not change)
    const form = new RepositoryForm({
        scan: urls.scan,
        configPlan: urls.configPlan,
        configCreate: urls.configCreate,
        fields: () => ({ flow: 'public', repository_url: repositoryUrl, git_branch: gitBranch }),
    });
    // svelte-ignore state_referenced_locally (the dev default of mount())
    let repositoryUrl = $state(flow.repositoryUrl);
    let branchFound = $state(false);
    let gitBranch = $state('main');
    let selectedBranch = $state('main');
    let gitSource = $state<'github' | 'other'>('other');
    let rateLimitRemaining = $state(0);
    let rateLimitReset = $state<string | number>(0);
    let checking = $state(false);
    let submitting = $state(false);
    let urlInput = $state<HTMLInputElement>();

    $effect(() => {
        tick().then(() => urlInput?.focus());
    });

    type CheckAnswer = {
        state: {
            repository_url: string;
            git_branch: string;
            base_directory: string;
            branchFound: boolean;
            selectedBranch: string;
            git_source: 'github' | 'other';
            rate_limit_remaining: number;
            rate_limit_reset: string | number;
        };
    };

    // loadBranch(). The Smart Scan of a found branch runs in its own request, so the branch shows at once and the scan shows its loading state.
    async function checkRepository(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (checking) return;
        checking = true;
        const answer = await post<CheckAnswer>(urls.checkPublic, {
            repository_url: repositoryUrl,
            rate_limit_remaining: rateLimitRemaining,
            rate_limit_reset: rateLimitReset,
            git_branch: gitBranch,
            base_directory: form.base_directory,
            selectedBranch,
            destination: pageDestination(),
        });
        checking = false;
        if (!answer.state) return;
        repositoryUrl = answer.state.repository_url;
        gitBranch = answer.state.git_branch;
        form.base_directory = answer.state.base_directory;
        branchFound = answer.state.branchFound;
        selectedBranch = answer.state.selectedBranch;
        gitSource = answer.state.git_source;
        rateLimitRemaining = answer.state.rate_limit_remaining;
        rateLimitReset = answer.state.rate_limit_reset;
        // Livewire loadBranch() returns on an error before the scan.
        if (answer.ok && branchFound) {
            await scan();
        }
    }

    async function scan(): Promise<void> {
        await form.scan();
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
            flow: 'public',
            repository_url: repositoryUrl,
            git_branch: gitBranch,
            destination: pageDestination(),
            ...form.payload('isStatic'),
        });
        if (answer.redirect) {
            openPage(answer.redirect);
            return;
        }
        submitting = false;
    }
</script>

<div class="mt-8 flex w-full max-w-none flex-col gap-6 lg:mt-3">
    <form onsubmit={checkRepository}>
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Public Git repository</h2>
                    <p>Connect a public repository over HTTPS and inspect its default branch.</p>
                </div>
            </div>
            <div class="application-settings-section-body">
                <div class="flex flex-col gap-2 sm:flex-row sm:items-end">
                    <div class="min-w-0 flex-1">
                        <Input required id="repository_url" label="Repository URL" bind:value={repositoryUrl} bind:input={urlInput}
                            placeholder="https://github.com/owner/repository">
                            {#snippet helper()}
                                <RepositoryUrlHelper {...texts.repositoryUrlHelper} />
                            {/snippet}
                        </Input>
                    </div>
                    <Button type="submit" class="w-full justify-center sm:w-auto" disabled={checking} showLoadingIndicator={false}>
                        {#if checking}
                            <svg class="size-3.5 shrink-0 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                <circle class="opacity-25" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="3" />
                                <path class="opacity-75" d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="3" stroke-linecap="round" />
                            </svg>
                        {/if}
                        Check repository
                    </Button>
                </div>
                <p class="mt-2 text-xs text-neutral-500 dark:text-fg-dim">
                    Need a sample? Browse
                    <a class="font-medium text-coollabs hover:underline dark:text-brand-light"
                        href="https://github.com/coollabsio/coolify-examples/" target="_blank">
                        Coolify Examples{' '}
                    </a>.
                </p>
            </div>
        </section>
    </form>

    {#if branchFound}
        <form onsubmit={submit}>
            <section class="application-settings-section">
                <div class="application-settings-section-header">
                    <div>
                        <h2>Build configuration</h2>
                        <p>Choose how Coolify builds and runs this repository.</p>
                    </div>
                    <BuildSubmitButton {form} {submitting} />
                </div>
                <div class="application-settings-section-body space-y-5">
                    {#if rateLimitRemaining && rateLimitReset}
                        <Callout type="info" title="Git provider rate limit">
                            {rateLimitRemaining} requests remain. The limit resets at
                            {rateLimitReset} UTC.
                        </Callout>
                    {/if}

                    <SmartScan {form} onscan={scan} />

                    <BuildGrid {form} nixpacksDeprecated={texts.nixpacksDeprecated} branchOnly={form.usesConfigFile}>
                        {#snippet branch()}
                            <Input id="git_branch" label="Branch" bind:value={gitBranch}
                                disabled={gitSource !== 'other'}
                                helper="You can choose another branch after the application is created." />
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
</div>
