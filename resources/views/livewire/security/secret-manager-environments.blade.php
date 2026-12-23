<fieldset class="space-y-3 rounded-lg border border-neutral-200 p-4 dark:border-white/[0.08]">
    <legend class="px-1 text-sm font-medium text-black dark:text-fg">Environment access</legend>
    <label class="flex cursor-pointer items-center gap-2 text-sm">
        <input type="checkbox" wire:model.live="restrictToEnvironments" />
        Restrict to selected environments
    </label>
    @if ($restrictToEnvironments)
        <div class="max-h-56 space-y-3 overflow-y-auto">
            @foreach (\App\Models\Environment::ownedByCurrentTeamAPI($teamId)->with('project')->get()->groupBy('project_id') as $projectEnvironments)
                <div class="space-y-1">
                    <div class="text-xs font-medium dark:text-fg-dim">{{ $projectEnvironments->first()->project->name }}</div>
                    @foreach ($projectEnvironments as $environment)
                        <label wire:key="grant-{{ $environment->uuid }}" class="flex cursor-pointer items-center gap-2 text-sm">
                            <input type="checkbox" wire:model.live="environmentUuids" value="{{ $environment->uuid }}" />
                            {{ $environment->name }}
                        </label>
                    @endforeach
                </div>
            @endforeach
        </div>
        @if (empty($environmentUuids))
            <p class="text-xs text-warning">No environments selected. This blocks all access to this token.</p>
        @endif
        <p class="text-xs dark:text-fg-dim">Removing access blocks future secret reads. Running containers keep their existing values.</p>
    @else
        <p class="text-xs dark:text-fg-dim">Available to all environments in this team.</p>
    @endif
    @error('environmentUuids')
        <p class="text-xs text-danger">{{ $message }}</p>
    @enderror
</fieldset>
