<script lang="ts">
    // livewire/project/new/cluster-github-private-repository-deploy-key.blade.php
    // (Livewire\Project\New\ClusterGithubPrivateRepositoryDeployKey). The server checks the key again on submit.
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import { openPage, post } from './api';
    import { firstErrors } from '@/lib/http';
    import ClusterBuildFields from './ClusterBuildFields.svelte';
    import ClusterDeploymentTarget from './ClusterDeploymentTarget.svelte';
    import type { ClusterGitFlow } from './clusterForm';
    import PrivateKeyList, { type KeyOption } from './PrivateKeyList.svelte';

    let { flow, urls }: { flow: ClusterGitFlow & { privateKeys: KeyOption[]; privateKeysUrl: string }; urls: Record<string, string> } = $props();

    let privateKeyId = $state<number | null>(null);
    // svelte-ignore state_referenced_locally (the values of mount())
    let deploymentTarget = $state(flow.deploymentTarget);
    // svelte-ignore state_referenced_locally
    let build = $state({ ...flow.defaults });
    let repositoryUrl = $state('');
    let branch = $state('main');
    let errors = $state<Record<string, string>>({});
    let submitting = $state(false);

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (submitting) return;
        submitting = true;
        const answer = await post(urls.storeClusterApplication, {
            flow: 'private-deploy-key',
            private_key_id: privateKeyId,
            deploymentTarget,
            repository_url: repositoryUrl,
            branch,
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

<div class="mt-8 flex w-full max-w-none flex-col gap-6 lg:mt-3">
    {#if privateKeyId === null}
        <PrivateKeyList privateKeys={flow.privateKeys} privateKeysUrl={flow.privateKeysUrl} onselect={(id) => (privateKeyId = id)} />
    {:else}
        <form onsubmit={submit}>
            <section class="application-settings-section">
                <div class="application-settings-section-header">
                    <div>
                        <h2>Repository configuration</h2>
                        <p>Enter the repository location and choose how Coolify should build it.</p>
                    </div>
                    <Button type="submit" isHighlighted loading={submitting}>Continue</Button>
                </div>
                <div class="application-settings-section-body space-y-5">
                    <ClusterDeploymentTarget bind:value={deploymentTarget} options={flow.deploymentTargets} error={errors.deploymentTarget} />
                    <Input id="repository_url" required label="Repository URL" bind:value={repositoryUrl} error={errors.repository_url}
                        placeholder="git@github.com:owner/repository.git"
                        helper="An SSH URL, such as git@github.com:owner/repository.git or ssh://git@host:2222/owner/repository.git. Add the public key of the deploy key to the repository." />
                    <div class="grid gap-4 sm:grid-cols-2">
                        <Input id="branch" required label="Branch" bind:value={branch} error={errors.branch} />
                        <Listbox id="build_pack" label="Build pack" required bind:value={build.build_pack} options={flow.buildPacks} error={errors.build_pack} />
                    </div>
                    <ClusterBuildFields bind:build {errors} {deploymentTarget} composeBuildPack={flow.composeBuildPack} />
                </div>
            </section>
        </form>
    {/if}
</div>
