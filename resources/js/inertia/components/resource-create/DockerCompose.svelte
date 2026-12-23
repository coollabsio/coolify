<script lang="ts">
    // livewire/project/new/docker-compose.blade.php (Livewire\Project\New\DockerCompose). Every error is a toast.
    import Button from '@/components/ui/Button.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { openPage, pageDestination, post } from './api';

    let { flow, urls }: { flow: { dockerComposeRaw: string }; urls: Record<string, string> } = $props();

    // svelte-ignore state_referenced_locally (the dev default of mount())
    let dockerComposeRaw = $state(flow.dockerComposeRaw);
    let submitting = $state(false);

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (submitting) return;
        submitting = true;
        const answer = await post(urls.storeApplication, { flow: 'docker-compose-empty', dockerComposeRaw, destination: pageDestination() });
        if (answer.redirect) {
            openPage(answer.redirect);
            return;
        }
        submitting = false;
    }
</script>

<div class="mt-8 w-full lg:mt-3">
    <form onsubmit={submit}>
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Docker Compose</h2>
                    <p>Create a multi-container service directly from a Compose file.</p>
                </div>
                <Button type="submit" isHighlighted loading={submitting}>Create service</Button>
            </div>
            <div class="application-settings-section-body">
                <Textarea useMonacoEditor monacoEditorLanguage="yaml" label="Docker Compose file"
                    rows={20} id="dockerComposeRaw" autofocus bind:value={dockerComposeRaw} placeholder={'services:\n  app:\n    image: nginx:alpine\n    ports:\n      - "80"\n'} />
            </div>
        </section>
    </form>
</div>
