<script lang="ts">
    // livewire/project/cluster-stack/partials/webhooks.blade.php (Sections\ClusterStackWebhooksSection).
    import Input from '@/components/ui/Input.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import type { SectionResource } from '../section';

    let { sectionProps }: { resource: SectionResource; sectionProps: { deployWebhook: string; hasGitSource: boolean } } = $props();
</script>

<div class="flex flex-col gap-6">
    <SettingsSection title="Deploy webhook"
        description="Deploy the stack from a CI pipeline or another tool. The request needs an API token with the deploy ability.">
        <Input id="deployWebhook" label="Deploy webhook (auth required)" readonly copyable value={sectionProps.deployWebhook}
            helper="Send a POST request with the header Authorization: Bearer <token>." />
    </SettingsSection>
    {#if sectionProps.hasGitSource}
        <SettingsSection title="Git push" description="A push to the branch of the stack deploys the whole stack.">
            <p class="text-xs text-neutral-500 dark:text-fg-dim">
                The Git source of the stack sends the push events. Each service that builds from the repository has its webhook settings on its <span class="font-medium">Webhooks</span> page.
            </p>
        </SettingsSection>
    {/if}
</div>
