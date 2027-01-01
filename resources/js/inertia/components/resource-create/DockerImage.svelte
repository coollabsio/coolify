<script lang="ts">
    // livewire/project/new/docker-image.blade.php (Livewire\Project\New\DockerImage). The server splits a pasted
    // complete reference (updatedImageName()) before it validates, and answers the split fields with the errors.
    import { tick } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import { openPage, post } from './api';
    import { firstErrors } from '@/lib/http';

    let { flow, urls }: {
        /** `deploymentTargets` is null with Nodes off: the target is the Docker server of the URL. */
        flow: { deploymentTarget: string; deploymentTargets: ListboxOption[] | null };
        urls: Record<string, string>;
    } = $props();

    // svelte-ignore state_referenced_locally (the value of mount())
    let deploymentTarget = $state(flow.deploymentTarget);
    let name = $state('');

    let imageName = $state('');
    let imageTag = $state('');
    let imageSha256 = $state('');
    let errors = $state<Record<string, string>>({});
    let submitting = $state(false);
    let nameInput = $state<HTMLInputElement>();

    $effect(() => {
        tick().then(() => nameInput?.focus());
    });

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (submitting) return;
        submitting = true;
        const answer = await post(urls.storeApplication, { flow: 'docker-image', imageName, imageTag, imageSha256, deploymentTarget, name });
        if (answer.redirect) {
            openPage(answer.redirect);
            return;
        }
        if (answer.values && 'imageName' in answer.values) {
            imageName = answer.values.imageName ?? '';
            imageTag = answer.values.imageTag ?? '';
            imageSha256 = answer.values.imageSha256 ?? '';
        }
        errors = firstErrors(answer.errors);
        submitting = false;
    }
</script>

<div class="mt-8 w-full max-w-[920px] lg:mt-3">
    <form onsubmit={submit}>
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Docker image</h2>
                    <p>Deploy an existing image from Docker Hub or another OCI registry.</p>
                </div>
                <Button type="submit" isHighlighted loading={submitting}>Create application</Button>
            </div>
            <div class="application-settings-section-body space-y-4">
                {#if flow.deploymentTargets}
                    <Listbox id="deploymentTarget" label="Deployment target" required bind:value={deploymentTarget} error={errors.deploymentTarget}
                        helper="Choose automatic cluster placement, a specific cluster server, or the selected Docker server."
                        placeholder="Select a deployment target" options={flow.deploymentTargets} />
                {/if}
                <Input id="imageName" label="Image name" bind:value={imageName} bind:input={nameInput} error={errors.imageName}
                    placeholder="nginx, ghcr.io/user/app:v1.2.3, or nginx:stable@sha256:…"
                    helper="Paste a complete image reference, or enter a name and use one of the optional fields below."
                    required />
                <div class="grid gap-3 sm:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] sm:items-end"
                    aria-label="Tag and SHA256 digest are mutually exclusive">
                    <Input id="imageTag" label="Tag" placeholder="latest" bind:value={imageTag} error={errors.imageTag}
                        helper="Use a mutable tag such as latest or v1.2.3." />
                    <div class="flex items-center justify-center text-xs font-semibold text-neutral-400 sm:h-9 dark:text-fg-faint">
                        <span>OR</span>
                    </div>
                    <Input id="imageSha256" label="SHA256 digest" bind:value={imageSha256} error={errors.imageSha256}
                        placeholder="59e02939b1bf39f16c93138a28727aec…"
                        helper="Use the 64-character digest without the sha256: prefix." />
                </div>
                {#if flow.deploymentTargets}
                    <div style={/^(cluster|node):/.test(deploymentTarget) ? undefined : 'display: none;'}>
                        <Input id="name" label="Name" placeholder="Defaults to the image name, for example nginx" bind:value={name} error={errors.name}
                            helper="Leave empty to name the application after the image." />
                    </div>
                {/if}
            </div>
        </section>
    </form>
</div>
