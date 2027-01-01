<script lang="ts">
    // Sections\ClusterEnvironmentVariablesSection: the variables of a cluster application or database, the read-only
    // variables of a preview, and one block for each service of a stack
    // (cluster-{application,stack}/partials/environment-variables.blade.php).
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import type { SectionResource } from '../section';
    import EnvironmentVariables, { type EnvironmentVariablesProps } from './EnvironmentVariables.svelte';

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps:
            | { kind: 'workload'; panel: EnvironmentVariablesProps }
            | { kind: 'preview'; variables: { key: string; isBuildtime: boolean; isRuntime: boolean }[] }
            | { kind: 'stack'; services: { id: string; title: string; panel: EnvironmentVariablesProps }[] };
    } = $props();

    const previewGrid = 'grid-cols-[minmax(0,1fr)_6rem_6rem]';
</script>

{#if sectionProps.kind === 'workload'}
    <EnvironmentVariables sectionProps={sectionProps.panel} />
{:else if sectionProps.kind === 'stack'}
    <div class="flex flex-col gap-10">
        {#each sectionProps.services as service (service.id)}
            <div id={service.id} class="flex flex-col gap-3">
                <h3 class="text-sm font-semibold text-black dark:text-fg">{service.title}</h3>
                <EnvironmentVariables sectionProps={service.panel} />
            </div>
        {/each}
    </div>
{:else}
    <SettingsSection id="environment-variables-section" title="Environment variables" flush={sectionProps.variables.length > 0}
        helper="The preview variables of the parent application, and its production values when the parent allows them. Edit them on the Environment Variables tab of the parent. They apply at the next deploy of the pull request.">
        {#if sectionProps.variables.length === 0}
            <p class="text-[13px] text-neutral-500 dark:text-fg-dim">This preview has no variables.</p>
        {:else}
            <div class="data-table-header {previewGrid}">
                <span>Name</span>
                <span class="text-center">Buildtime</span>
                <span class="text-center">Runtime</span>
            </div>
            <div class="data-table w-full">
                {#each sectionProps.variables as variable (variable.key)}
                    <div class="data-table-row {previewGrid} py-2!">
                        <span class="truncate font-mono text-[12px]">{variable.key}</span>
                        <span class="text-center text-[12px]">{variable.isBuildtime ? 'Yes' : 'No'}</span>
                        <span class="text-center text-[12px]">{variable.isRuntime ? 'Yes' : 'No'}</span>
                    </div>
                {/each}
            </div>
        {/if}
    </SettingsSection>
{/if}
