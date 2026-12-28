<script lang="ts">
    // livewire/project/new/github-private-repository-deploy-key.blade.php (Livewire\Project\New\GithubPrivateRepositoryDeployKey).
    // The key list holds only keys that the user may use as deploy keys; the server checks the key again on scan and submit.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { openPage, pageDestination, post } from './api';
    import BaseDirectory from './BaseDirectory.svelte';
    import BuildGrid from './BuildGrid.svelte';
    import FileSelectors from './FileSelectors.svelte';
    import BuildSubmitButton from './BuildSubmitButton.svelte';
    import { RepositoryForm } from './repositoryForm.svelte';
    import SmartScan from './SmartScan.svelte';
    import { firstErrors } from '@/lib/http';

    type KeyOption = { id: number; name: string; description: string | null };

    let { flow, urls, texts }: {
        flow: { repositoryUrl: string; privateKeys: KeyOption[]; privateKeysUrl: string };
        urls: Record<string, string>;
        texts: { nixpacksDeprecated: string };
    } = $props();

    // svelte-ignore state_referenced_locally (the endpoints do not change)
    const form = new RepositoryForm({
        scan: urls.scan,
        configPlan: urls.configPlan,
        configCreate: urls.configCreate,
        fields: () => ({ flow: 'private-deploy-key', private_key_id: privateKeyId, repository_url: repositoryUrl, git_branch: gitBranch }),
    });
    let step = $state<'private_keys' | 'repository'>('private_keys');
    let privateKeyId = $state<number | null>(null);
    // svelte-ignore state_referenced_locally (the dev default of mount())
    let repositoryUrl = $state(flow.repositoryUrl);
    let gitBranch = $state('');
    let errors = $state<Record<string, string>>({});
    let submitting = $state(false);

    // setPrivateKey()
    function setPrivateKey(id: number): void {
        privateKeyId = id;
        step = 'repository';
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
            flow: 'private-deploy-key',
            private_key_id: privateKeyId,
            repository_url: repositoryUrl,
            branch: gitBranch,
            destination: pageDestination(),
            ...form.payload('is_static'),
        });
        if (answer.redirect) {
            openPage(answer.redirect);
            return;
        }
        errors = firstErrors(answer.errors);
        form.errors = { ...errors };
        submitting = false;
    }
</script>

<div class="mt-8 flex w-full max-w-none flex-col gap-6 lg:mt-3">
    {#if step === 'private_keys'}
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Private repository</h2>
                    <p>Choose the SSH key Coolify will use to clone this repository.</p>
                </div>
            </div>
            <div class="application-settings-section-body p-0!">
                {#each flow.privateKeys as key (key.id)}
                    <button type="button"
                        class="group flex w-full items-center gap-3 border-b border-neutral-200 px-4 py-3 text-left transition-colors last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.06] dark:hover:bg-white/[0.025]"
                        onclick={() => setPrivateKey(key.id)}>
                        <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                            <Reicon name="keys" />
                        </div>
                        <div class="min-w-0 flex-1">
                            <div class="truncate text-sm font-semibold text-black dark:text-fg">{key.name}</div>
                            <p class="mt-0.5 truncate text-xs text-neutral-500 dark:text-fg-dim">
                                {key.description || 'SSH deploy key'}
                            </p>
                        </div>
                    </button>
                {:else}
                    <Empty title="No private keys" description="Create an SSH key before connecting a private repository." iconName="keys">
                        <AppLink class="button" href={flow.privateKeysUrl}>
                            Create private key
                        </AppLink>
                    </Empty>
                {/each}
            </div>
        </section>
    {/if}

    {#if step === 'repository'}
        <form onsubmit={submit}>
            <section class="application-settings-section">
                <div class="application-settings-section-header">
                    <div>
                        <h2>Repository configuration</h2>
                        <p>Enter the repository location and choose how Coolify should build it.</p>
                    </div>
                    <BuildSubmitButton {form} {submitting} />
                </div>
                <div class="application-settings-section-body space-y-5">
                    <Input id="repository_url" required label="Repository URL" bind:value={repositoryUrl} error={errors.repository_url}
                        placeholder="git@github.com:owner/repository.git" />
                    <BuildGrid {form} nixpacksDeprecated={texts.nixpacksDeprecated} deployKey instantSaveToast={false} branchOnly={form.usesConfigFile}>
                        {#snippet branch()}
                            <Input id="branch" required label="Branch" bind:value={gitBranch} error={errors.branch} />
                        {/snippet}
                    </BuildGrid>

                    {#if !form.usesConfigFile}
                        <BaseDirectory {form} />
                    {/if}

                    <SmartScan {form} onscan={scan} />

                    {#if !form.usesConfigFile}
                        <FileSelectors {form} />
                    {/if}
                </div>
            </section>
        </form>
    {/if}
</div>
