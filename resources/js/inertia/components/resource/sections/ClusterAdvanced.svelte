<script lang="ts">
    // livewire/project/cluster-application/partials/advanced.blade.php (Sections\ClusterAdvancedSection): the webhook
    // deployment settings and the Git options of a Git application on a cluster.
    import ClusterGitOptions from '@/components/cluster-git-options/ClusterGitOptions.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import type { ComponentProps } from 'svelte';
    import InstantSettings, { type InstantSetting } from '../InstantSettings.svelte';
    import type { SectionResource } from '../section';

    let { resource, sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            deployment: Record<string, boolean>;
            gitOptions: ComponentProps<typeof ClusterGitOptions>['form'];
            urls: { deployment: string; gitOptions: string };
        };
    } = $props();

    const settings: InstantSetting[] = [
        {
            field: 'isAutoDeployEnabled',
            label: 'Auto deploy',
            helper: 'Automatically deploy new commits based on Git webhooks.',
            options: [[true, 'Deploy on push (webhooks)'], [false, 'Manual deployments only']],
        },
        {
            field: 'isAutoCancelQueuedDeploymentsEnabled',
            label: 'Queued webhook deployments',
            helper: 'A push that arrives while a build runs waits until the build ends. When a newer push arrives, cancel the older webhook builds that still wait, so only the latest commit is built. Manual, API, and rollback deployments are never cancelled.',
            options: [[true, 'Cancel when a newer push arrives'], [false, 'Deploy every push']],
            disabled: (form) => form.isAutoCancelBuildingDeploymentsEnabled,
        },
        {
            field: 'isAutoCancelBuildingDeploymentsEnabled',
            label: 'Building webhook deployments',
            helper: 'When a newer push arrives, also stop the older webhook build that is still building. A build that already deploys always finishes. This also cancels the waiting webhook builds.',
            options: [[false, 'Let the build finish'], [true, 'Stop the build when a newer push arrives']],
        },
    ];
</script>

<SettingsSection id="advanced-build-section" title="Build & deploy"
    helper="How deployments start, and how the repository is cloned.">
    <SettingsSubsection id="advanced-deployment-section" title="Deployment" helper="Automatic deployments from Git webhooks." first>
        <InstantSettings {settings} form={sectionProps.deployment} url={sectionProps.urls.deployment} disabled={!resource.canUpdate} />
    </SettingsSubsection>
    <ClusterGitOptions form={sectionProps.gitOptions} url={sectionProps.urls.gitOptions} canUpdate={resource.canUpdate} />
</SettingsSection>
