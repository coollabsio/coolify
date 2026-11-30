<div x-data="{
    selectedCloneProject: {{ (int) $resource->project_id }},
    selectedCloneEnvironment: {{ (int) $resource->environment_id }},
    selectedMoveProject: null,
    selectedMoveEnvironment: null,
    currentProjectId: {{ (int) $resource->project_id }},
    currentEnvironmentId: {{ (int) $resource->environment_id }},
    projects: @js(
        $projects->map(
            fn ($project) => [
                'id' => $project->id,
                'name' => $project->name,
                'environments' => $project->environments->map(
                    fn ($environment) => ['id' => $environment->id, 'name' => $environment->name],
                )->values(),
            ],
        )->values(),
    ),
    environmentsOf(projectId) {
        const project = this.projects.find(project => project.id == projectId);
        return project ? project.environments : [];
    },
    get projectOptions() {
        return this.projects.map(project => ({
            value: project.id,
            label: project.name + (project.id == this.currentProjectId ? ' (current)' : ''),
        }));
    },
    get cloneEnvironmentOptions() {
        return this.environmentsOf(this.selectedCloneProject).map(environment => ({
            value: environment.id,
            label: environment.name + (environment.id == this.currentEnvironmentId ? ' (current)' : ''),
        }));
    },
    get moveEnvironmentOptions() {
        return this.environmentsOf(this.selectedMoveProject)
            .filter(environment => environment.id != this.currentEnvironmentId)
            .map(environment => ({ value: environment.id, label: environment.name }));
    }
}" x-init="
    $watch('selectedCloneProject', () => selectedCloneEnvironment = null);
    $watch('selectedMoveProject', () => selectedMoveEnvironment = null);
" class="flex flex-col gap-6">
    @if ($canUpdate)
        <x-application.settings-section id="clone-resource-section" title="Clone resource"
            helper="Create a copy of this resource in a project and environment of the same team. The clone runs on the same cluster.">
            <x-callout type="info" title="What is copied">
                @if ($kind === 'stack')
                    Cloning creates a new stack from the same Compose file{{ $resource->hasGitSource() ? ' and Git source' : '' }}.
                    Generated values, such as passwords and domains, are new. Variables that you added to a service,
                    scheduled tasks, and tags are copied.
                @else
                    Cloning copies the settings, environment variables, scheduled tasks, backup schedules, tags, and volumes.
                    Published ports are not copied{{ $kind === 'application' ? ', and domains are not copied' : '' }},
                    because each one can belong to only one resource. Add them to the clone.
                @endif
                The volumes of the clone start empty: Coolify does not copy volume data. The clone does not start
                until you deploy it.
            </x-callout>

            <div class="mt-4 grid gap-4 md:grid-cols-2">
                <x-forms.listbox id="clone-resource-project" label="Project" :wire="false"
                    x-model="selectedCloneProject" x-effect="options = projectOptions"
                    placeholder="Choose a project…" />

                <x-forms.listbox id="clone-resource-environment" label="Environment" :wire="false"
                    x-model="selectedCloneEnvironment" x-effect="options = cloneEnvironmentOptions"
                    x-bind:disabled="!selectedCloneProject || cloneEnvironmentOptions.length === 0"
                    placeholder="Choose an environment…" />
            </div>

            <div
                class="mt-4 flex flex-col gap-3 border-t border-neutral-200 pt-4 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.07]">
                <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                    The running resource will not be changed.
                </p>
                <x-forms.button x-bind:disabled="!selectedCloneEnvironment"
                    @click="$wire.cloneTo(selectedCloneEnvironment)">
                    Clone resource
                </x-forms.button>
            </div>
        </x-application.settings-section>

        <x-application.settings-section id="move-resource-section" title="Move resource"
            helper="Transfer this resource to another project environment without changing the running deployment.">
            <x-callout type="info" title="What changes">
                @if ($kind === 'stack')
                    All services of the stack move with it.
                @elseif ($kind === 'application')
                    The previews of the application move with it.
                @endif
                The containers keep running. Their <code>coolify.project</code> and <code>coolify.environment</code>
                labels change on the next deploy. Internal DNS names do not change.
            </x-callout>
            @if ($environmentReferences !== [])
                <x-callout type="warning" title="Shared variables" class="mt-4">
                    {{ implode(', ', $environmentReferences) }} {{ count($environmentReferences) === 1 ? 'uses a shared variable' : 'use shared variables' }}
                    of the project or environment. After the move, the next deploy reads the shared variables of the new
                    project and environment. Create them there first.
                </x-callout>
            @endif

            @if ($projects->count() > 0)
                <div class="mt-4 grid gap-4 md:grid-cols-2">
                    <x-forms.listbox id="move-resource-project" label="Project" :wire="false"
                        x-model="selectedMoveProject" x-effect="options = projectOptions"
                        placeholder="Choose a project…" />

                    <x-forms.listbox id="move-resource-environment" label="Environment"
                        helper="The current environment is excluded." :wire="false"
                        x-model="selectedMoveEnvironment" x-effect="options = moveEnvironmentOptions"
                        x-bind:disabled="!selectedMoveProject || moveEnvironmentOptions.length === 0"
                        placeholder="Choose an environment…" />
                </div>

                <div x-show="selectedMoveEnvironment" x-cloak
                    class="mt-4 flex flex-col gap-3 border-t border-neutral-200 pt-4 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.07]">
                    <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                        All configuration will move with the resource.
                    </p>
                    <x-forms.button @click="$wire.moveTo(selectedMoveEnvironment)">
                        Move resource
                    </x-forms.button>
                </div>
            @else
                <x-empty size="sm" title="No destination environments"
                    description="Create another project or environment before moving this resource."
                    icon-name="projects" />
            @endif
        </x-application.settings-section>
    @else
        <x-callout type="danger" title="Insufficient permissions">
            You do not have permission to clone or move this resource. Contact a team administrator for access.
        </x-callout>
    @endif
</div>
