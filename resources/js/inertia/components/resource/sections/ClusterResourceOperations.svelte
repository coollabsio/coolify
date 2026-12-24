<script lang="ts">
    // Sections\ClusterResourceOperationsSection: livewire/project/shared/cluster-resource-operations.blade.php. Clone or move a
    // cluster application, database, or stack to another environment of its team.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { openPage } from '@/lib/shell.svelte';
    import { untrack } from 'svelte';
    import { sectionRequest, type SectionResource } from '../section';

    type Environment = { id: number; name: string };
    type Operations = {
        kind: 'application' | 'database' | 'stack';
        hasGitSource: boolean;
        projectId: number;
        environmentId: number;
        /** The environment variables that use a shared variable of the project or environment. */
        environmentReferences: string[];
        projects: { id: number; name: string; environments: Environment[] }[];
        urls: { clone: string; move: string };
    };

    let { sectionProps }: {
        resource: SectionResource;
        /** Null when the user may not update the resource. */
        sectionProps: { operations: Operations | null };
    } = $props();

    const operations = $derived(sectionProps.operations);

    let cloneProject = $state<ListboxValue>(untrack(() => operations?.projectId ?? null));
    let cloneEnvironment = $state<ListboxValue>(untrack(() => operations?.environmentId ?? null));
    let moveProject = $state<ListboxValue>(null);
    let moveEnvironment = $state<ListboxValue>(null);
    let busy = $state<'clone' | 'move' | null>(null);

    const environmentsOf = (projectId: ListboxValue): Environment[] => operations?.projects.find((project) => project.id === projectId)?.environments ?? [];
    const projectOptions = $derived<ListboxOption[]>((operations?.projects ?? []).map((project) => ({
        value: project.id,
        label: project.name + (project.id === operations?.projectId ? ' (current)' : ''),
    })));
    const cloneEnvironmentOptions = $derived<ListboxOption[]>(environmentsOf(cloneProject).map((environment) => ({
        value: environment.id,
        label: environment.name + (environment.id === operations?.environmentId ? ' (current)' : ''),
    })));
    const moveEnvironmentOptions = $derived<ListboxOption[]>(environmentsOf(moveProject)
        .filter((environment) => environment.id !== operations?.environmentId)
        .map((environment) => ({ value: environment.id, label: environment.name })));

    async function run(action: 'clone' | 'move', url: string, environmentId: ListboxValue): Promise<void> {
        busy = action;
        const result = await sectionRequest<{ redirect?: string }>(url, { environmentId }, { reload: [] });
        busy = null;
        if (result.ok && result.body?.redirect) {
            openPage(result.body.redirect);
        }
    }
</script>

<div class="flex flex-col gap-6">
    {#if operations}
        {@const { kind, environmentReferences, urls } = operations}
        <SettingsSection id="clone-resource-section" title="Clone resource"
            helper="Create a copy of this resource in a project and environment of the same team. The clone runs on the same cluster.">
            <Callout type="info" title="What is copied">
                {#if kind === 'stack'}
                    Cloning creates a new stack from the same Compose file{operations.hasGitSource ? ' and Git source' : ''}.
                    Generated values, such as passwords and domains, are new. Variables that you added to a service,
                    scheduled tasks, and tags are copied.
                {:else}
                    Cloning copies the settings, environment variables, scheduled tasks, backup schedules, tags, and volumes.
                    Published ports are not copied{kind === 'application' ? ', and domains are not copied' : ''},
                    because each one can belong to only one resource. Add them to the clone.
                {/if}
                The volumes of the clone start empty: Coolify does not copy volume data. The clone does not start
                until you deploy it.
            </Callout>

            <div class="mt-4 grid gap-4 md:grid-cols-2">
                <Listbox id="clone-resource-project" label="Project" options={projectOptions} placeholder="Choose a project…"
                    bind:value={cloneProject} onchange={() => { cloneEnvironment = null; }} />
                <Listbox id="clone-resource-environment" label="Environment" options={cloneEnvironmentOptions}
                    disabled={!cloneProject || cloneEnvironmentOptions.length === 0} placeholder="Choose an environment…"
                    bind:value={cloneEnvironment} />
            </div>

            <div class="mt-4 flex flex-col gap-3 border-t border-neutral-200 pt-4 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.07]">
                <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                    The running resource will not be changed.
                </p>
                <Button disabled={!cloneEnvironment} loading={busy === 'clone'} onclick={() => run('clone', urls.clone, cloneEnvironment)}>
                    Clone resource
                </Button>
            </div>
        </SettingsSection>

        <SettingsSection id="move-resource-section" title="Move resource"
            helper="Transfer this resource to another project environment without changing the running deployment.">
            <Callout type="info" title="What changes">
                {#if kind === 'stack'}
                    All services of the stack move with it.
                {:else if kind === 'application'}
                    The previews of the application move with it.
                {/if}
                The containers keep running. Their <code>coolify.project</code> and <code>coolify.environment</code>
                labels change on the next deploy. Internal DNS names do not change.
            </Callout>
            {#if environmentReferences.length > 0}
                <Callout type="warning" title="Shared variables" class="mt-4">
                    {environmentReferences.join(', ')} {environmentReferences.length === 1 ? 'uses a shared variable' : 'use shared variables'}
                    of the project or environment. After the move, the next deploy reads the shared variables of the new
                    project and environment. Create them there first.
                </Callout>
            {/if}

            {#if operations.projects.length > 0}
                <div class="mt-4 grid gap-4 md:grid-cols-2">
                    <Listbox id="move-resource-project" label="Project" options={projectOptions} placeholder="Choose a project…"
                        bind:value={moveProject} onchange={() => { moveEnvironment = null; }} />
                    <Listbox id="move-resource-environment" label="Environment" helper="The current environment is excluded."
                        options={moveEnvironmentOptions} disabled={!moveProject || moveEnvironmentOptions.length === 0}
                        placeholder="Choose an environment…" bind:value={moveEnvironment} />
                </div>

                {#if moveEnvironment}
                    <div class="mt-4 flex flex-col gap-3 border-t border-neutral-200 pt-4 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.07]">
                        <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                            All configuration will move with the resource.
                        </p>
                        <Button loading={busy === 'move'} onclick={() => run('move', urls.move, moveEnvironment)}>Move resource</Button>
                    </div>
                {/if}
            {:else}
                <Empty size="sm" title="No destination environments"
                    description="Create another project or environment before moving this resource." iconName="projects" />
            {/if}
        </SettingsSection>
    {:else}
        <Callout type="danger" title="Insufficient permissions">
            You do not have permission to clone or move this resource. Contact a team administrator for access.
        </Callout>
    {/if}
</div>
