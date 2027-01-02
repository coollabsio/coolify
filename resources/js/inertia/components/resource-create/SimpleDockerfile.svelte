<script lang="ts">
    // livewire/project/new/simple-dockerfile.blade.php (Livewire\Project\New\SimpleDockerfile).
    import Button from '@/components/ui/Button.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { openPage, pageDestination, post } from './api';
    import { firstErrors } from '@/lib/http';

    let { flow, urls }: { flow: { dockerfile: string }; urls: Record<string, string> } = $props();

    // svelte-ignore state_referenced_locally (the dev default of mount())
    let dockerfile = $state(flow.dockerfile);
    let errors = $state<Record<string, string>>({});
    let submitting = $state(false);

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (submitting) return;
        submitting = true;
        const answer = await post(urls.storeApplication, { flow: 'dockerfile', dockerfile, destination: pageDestination() });
        if (answer.redirect) {
            openPage(answer.redirect);
            return;
        }
        errors = firstErrors(answer.errors);
        submitting = false;
    }
</script>

<div class="mt-8 w-full max-w-none lg:mt-3">
    <form onsubmit={submit}>
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Dockerfile</h2>
                    <p>Create an application directly from a Dockerfile without connecting a Git repository.</p>
                </div>
                <Button type="submit" isHighlighted loading={submitting}>Create application</Button>
            </div>
            <div class="application-settings-section-body p-0!">
                <Textarea useMonacoEditor monacoEditorLanguage="dockerfile" rows={20}
                    id="dockerfile" autofocus bind:value={dockerfile} error={errors.dockerfile} placeholder={'FROM nginx\nEXPOSE 80\nCMD ["nginx", "-g", "daemon off;"]\n'} />
            </div>
        </section>
    </form>
</div>
