<script lang="ts">
    // livewire/project/new/cluster-dockerfile.blade.php (Livewire\Project\New\ClusterDockerfile).
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { openPage, post } from './api';
    import { firstErrors } from '@/lib/http';
    import ClusterDeploymentTarget from './ClusterDeploymentTarget.svelte';

    let { flow, urls }: {
        flow: { deploymentTarget: string; deploymentTargets: ListboxOption[]; dockerfile: string };
        urls: Record<string, string>;
    } = $props();

    // svelte-ignore state_referenced_locally (the values of mount())
    let deploymentTarget = $state(flow.deploymentTarget);
    // svelte-ignore state_referenced_locally
    let dockerfile = $state(flow.dockerfile);
    let name = $state('');
    let errors = $state<Record<string, string>>({});
    let submitting = $state(false);

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (submitting) return;
        submitting = true;
        const answer = await post(urls.storeClusterApplication, { flow: 'dockerfile', deploymentTarget, dockerfile, name });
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
                    <h2>Dockerfile</h2>
                    <p>Create an application directly from a Dockerfile without connecting a Git repository. Coolify builds it on a cluster server with an empty build context.</p>
                </div>
                <Button type="submit" isHighlighted loading={submitting}>Create application</Button>
            </div>
            <div class="application-settings-section-body space-y-4">
                <div class="grid gap-4 sm:grid-cols-2">
                    <ClusterDeploymentTarget bind:value={deploymentTarget} options={flow.deploymentTargets} error={errors.deploymentTarget} />
                    <Input id="name" label="Name" placeholder="Defaults to dockerfile" bind:value={name} error={errors.name}
                        helper="Leave empty to name the application dockerfile." />
                </div>
            </div>
            <div class="application-settings-section-body p-0!">
                <Textarea useMonacoEditor monacoEditorLanguage="dockerfile" rows={20}
                    id="dockerfile" autofocus bind:value={dockerfile} error={errors.dockerfile} placeholder={'FROM nginx\nEXPOSE 80\nCMD ["nginx", "-g", "daemon off;"]\n'} />
            </div>
        </section>
    </form>
</div>
