<script lang="ts">
    // livewire/project/new/cluster-git-repository.blade.php (Livewire\Project\New\ClusterGitRepository).
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import { tick } from 'svelte';
    import { openPage, post } from './api';
    import { firstErrors } from '@/lib/http';
    import ClusterBuildFields from './ClusterBuildFields.svelte';
    import ClusterDeploymentTarget from './ClusterDeploymentTarget.svelte';
    import type { ClusterGitFlow } from './clusterForm';

    let { flow, urls }: { flow: ClusterGitFlow; urls: Record<string, string> } = $props();

    // svelte-ignore state_referenced_locally (the values of mount())
    let deploymentTarget = $state(flow.deploymentTarget);
    // svelte-ignore state_referenced_locally
    let build = $state({ ...flow.defaults });
    let repository = $state('');
    let branch = $state('main');
    let name = $state('');
    let errors = $state<Record<string, string>>({});
    let submitting = $state(false);
    let repositoryInput = $state<HTMLInputElement>();

    $effect(() => {
        tick().then(() => repositoryInput?.focus());
    });

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (submitting) return;
        submitting = true;
        const { build_pack: buildPack, base_directory: baseDirectory, ...options } = build;
        const answer = await post(urls.storeClusterApplication, { flow: 'public', deploymentTarget, repository, branch, name, buildPack, baseDirectory, ...options });
        if (answer.redirect) {
            openPage(answer.redirect);
            return;
        }
        errors = firstErrors(answer.errors);
        submitting = false;
    }
</script>

<div class="mt-8 w-full max-w-none lg:mt-3">
    <form onsubmit={submit} class="flex flex-col gap-6">
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Public Git repository</h2>
                    <p>Coolify builds the repository on a cluster server and deploys the image.</p>
                </div>
            </div>
            <div class="application-settings-section-body space-y-4">
                <ClusterDeploymentTarget bind:value={deploymentTarget} options={flow.deploymentTargets} error={errors.deploymentTarget} />
                <div>
                    <Input id="repository" label="Repository URL" bind:value={repository} bind:input={repositoryInput} error={errors.repository}
                        placeholder="https://github.com/owner/repository"
                        helper="The https:// URL of a public repository. Coolify reads it without credentials."
                        required />
                    <p class="mt-2 text-xs text-neutral-500 dark:text-fg-dim">
                        Need a sample? Browse
                        <a class="font-medium text-coollabs hover:underline dark:text-brand-light"
                            href="https://github.com/coollabsio/coolify-examples/" target="_blank">
                            Coolify Examples{' '}
                        </a>.
                    </p>
                </div>
            </div>
        </section>

        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Build configuration</h2>
                    <p>Choose how Coolify builds and runs this repository.</p>
                </div>
                <Button type="submit" isHighlighted loading={submitting}>Continue</Button>
            </div>
            <div class="application-settings-section-body space-y-5">
                <div class="grid gap-4 sm:grid-cols-2">
                    <Input id="branch" label="Branch" placeholder="main" required bind:value={branch} error={errors.branch} />
                    <Listbox id="buildPack" label="Build pack" required bind:value={build.build_pack} options={flow.buildPacks} error={errors.buildPack} />
                </div>
                <ClusterBuildFields bind:build {errors} {deploymentTarget} composeBuildPack={flow.composeBuildPack} baseDirectoryName="baseDirectory"
                    baseDirectoryHelper="Repository directory used as the build root. Leave empty for the root." />
                <Input id="name" label="Name" placeholder="Defaults to the repository name" bind:value={name} error={errors.name}
                    helper="Leave empty to name the application after the repository." />
            </div>
        </section>
    </form>
</div>
