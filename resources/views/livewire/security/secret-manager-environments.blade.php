<div class="space-y-3">
    <x-forms.listbox id="restrictToEnvironments" :htmlId="$this->getId().'-environment-access'"
        label="Environment access" :live="true" :options="[
            ['value' => false, 'label' => 'All team environments'],
            ['value' => true, 'label' => 'Selected environments'],
        ]" helper="Use separate provider tokens for production and staging. Limit each token to the secrets it needs at the provider." />

    @if ($restrictToEnvironments)
        @php
            $projects = \App\Models\Environment::ownedByCurrentTeamAPI($teamId)->with('project')->get()->groupBy('project_id');
        @endphp
        <div class="overflow-hidden rounded-lg border border-neutral-200 dark:border-white/[0.08]"
            x-data="{ search: '', shows(project, environment) { return [project, environment].some(name => name.toLowerCase().includes(this.search.trim().toLowerCase())) } }">
            <div class="flex items-center gap-3 border-b border-neutral-200 p-2 dark:border-white/[0.08]">
                <div class="relative min-w-0 flex-1">
                    <x-reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input type="search" class="input h-8! w-full pl-8! text-[12px]!" name="environmentSearch" x-model="search" @keydown.enter.prevent
                        aria-label="Search projects and environments" placeholder="Search projects and environments" />
                </div>
                <span class="shrink-0 pr-1 text-[11px] text-neutral-500 dark:text-fg-dim">{{ count($environmentUuids) }} selected</span>
            </div>
            <div class="max-h-56 divide-y divide-neutral-200 overflow-y-auto dark:divide-white/[0.06]">
                @forelse ($projects as $projectId => $projectEnvironments)
                    @php($projectName = $projectEnvironments->first()->project->name)
                    <div wire:key="project-grants-{{ $projectId }}" class="p-1"
                        x-data="{
                            project: @js($projectName),
                            environments: @js($projectEnvironments->map->only(['uuid', 'name'])->values()),
                            shownIds() { return this.environments.filter(({ name }) => this.shows(this.project, name)).map(({ uuid }) => uuid) },
                        }"
                        x-show="shownIds().length > 0">
                        <div class="flex items-center gap-2 py-1 pr-1 pl-2.5">
                            <x-reicon name="folder" class="size-3.5 shrink-0 text-neutral-500 dark:text-fg-dim" />
                            <span class="min-w-0 flex-1 truncate text-[12px] font-semibold text-black dark:text-fg" title="{{ $projectName }}">{{ $projectName }}</span>
                            <button type="button" class="button h-7! px-2.5! text-[11px]!"
                                @click="$wire.$set('environmentUuids', [...new Set([...$wire.environmentUuids, ...shownIds()])])">Select all</button>
                            <button type="button" class="button h-7! px-2.5! text-[11px]!"
                                @click="$wire.$set('environmentUuids', $wire.environmentUuids.filter(id => !shownIds().includes(id)))">Clear all</button>
                        </div>
                        @foreach ($projectEnvironments as $environment)
                            <div wire:key="grant-{{ $environment->uuid }}" x-show="shows(project, @js($environment->name))">
                                <x-forms.checkbox id="environment-{{ $environment->uuid }}" :label="e($environment->name)"
                                    :domValue="$environment->uuid" fullWidth wire:model.live="environmentUuids" />
                            </div>
                        @endforeach
                    </div>
                @empty
                    <p class="p-3 text-xs text-neutral-500 dark:text-fg-dim">No environments available.</p>
                @endforelse
            </div>
        </div>

        @if (!empty($affectedResources))
            <x-callout type="warning" title="These resources will lose access when you save">
                <ul class="max-h-32 list-disc overflow-y-auto pl-4">
                    @foreach ($affectedResources as $resourceName)
                        <li>{{ $resourceName }}</li>
                    @endforeach
                </ul>
                Their next deployment can fail.
            </x-callout>
        @endif
        @if (empty($environmentUuids))
            <p class="text-xs text-warning">No environments selected. This blocks all access to this token.</p>
        @endif
        <p class="text-[11px] text-neutral-500 dark:text-fg-dim">Removing access blocks future secret reads. Running containers keep their existing values.</p>
    @endif
    @error('environmentUuids')
        <p class="text-xs text-danger">{{ $message }}</p>
    @enderror
</div>
