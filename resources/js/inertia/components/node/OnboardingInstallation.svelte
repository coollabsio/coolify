<script lang="ts" module>
    import type { CheckpointStatus } from '@/components/server/CheckpointItem.svelte';
    import type { ImageStorageChoice } from './OnboardingImageStorage.svelte';

    /** NodeOnboarding::progress(). */
    export type InstallationStep = {
        status: string;
        title: string;
        message: string;
        steps: { title: string; description: string; status: CheckpointStatus }[];
        failure: { error: string | null; details: Record<string, string>; output: string } | null;
        imageStorage: ImageStorageChoice | null;
    };
</script>

<script lang="ts">
    // Step 3 of livewire/node/onboarding.blade.php: the progress of the installation.
    import { router } from '@inertiajs/svelte';
    import { sectionRequest } from '@/components/resource/section';
    import CheckpointItem from '@/components/server/CheckpointItem.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import OnboardingDetails from './OnboardingDetails.svelte';

    let { installation, nodeUrl, retryUrl, projectsUrl }: { installation: InstallationStep; nodeUrl: string; retryUrl: string; projectsUrl: string } = $props();

    let retrying = $state(false);

    async function retry(): Promise<void> {
        retrying = true;
        const { ok } = await sectionRequest(retryUrl, {}, { reload: [] });
        if (ok) {
            router.reload({ onFinish: () => (retrying = false) });
        } else {
            retrying = false;
        }
    }
</script>

{#snippet retryAction()}
    <Button isHighlighted loading={retrying} onclick={retry}>Retry installation</Button>
{/snippet}

{#snippet readyActions()}
    <AppLink href={nodeUrl} class="button">View server</AppLink><AppLink href={projectsUrl} class="button button-highlighted">Deploy an application</AppLink>
{/snippet}

<SettingsSection title={installation.title}
    actions={installation.status === 'failed' ? retryAction : installation.status === 'ready' ? readyActions : undefined}>
    <p class="mb-4 text-[13px] text-neutral-500 dark:text-fg-dim">{installation.message}</p>
    <div class="-mx-4 divide-y divide-neutral-200 dark:divide-white/[0.08]">
        {#each installation.steps as step (step.title)}
            <CheckpointItem {...step} />
        {/each}
    </div>
    {#if installation.failure}
        <div class="mt-4 rounded-lg border border-red-500/20 bg-red-500/10 p-3 text-[12px] text-red-700 dark:text-red-300">{installation.failure.error}</div>
        <OnboardingDetails summary="Technical details" class="mt-3">
            <div class="border-t border-neutral-200 p-3 dark:border-white/[0.08]">
                <dl class="grid grid-cols-1 gap-3 text-[12px] sm:grid-cols-2">
                    {#each Object.entries(installation.failure.details) as [label, value] (label)}
                        <div>
                            <dt class="text-neutral-500 dark:text-fg-faint">{label}</dt>
                            <dd class={['mt-0.5 font-medium', label === 'Server' && 'break-all']}>{value}</dd>
                        </div>
                    {/each}
                </dl>
                <div class="mt-3">
                    <p class="mb-1.5 text-[11px] font-medium text-neutral-500 dark:text-fg-faint">Error output</p>
                    <pre class="max-h-64 overflow-auto whitespace-pre-wrap break-words rounded-md bg-neutral-100 p-3 font-mono text-[11px] leading-5 text-neutral-800 select-text dark:bg-black/30 dark:text-fg-dim">{installation.failure.output}</pre>
                </div>
            </div>
        </OnboardingDetails>
    {/if}
</SettingsSection>
