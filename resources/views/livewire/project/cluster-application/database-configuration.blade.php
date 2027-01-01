<div class="flex flex-col gap-6">
    @if ($configPath !== null)
        <x-application.settings-section id="database-configuration-section" title="Configuration"
            description="Override the {{ $type->label() }} configuration of this container.">
            @unless ($supported)
                <x-callout type="warning" title="Upgrade Sentinel to use a custom configuration">
                    A custom configuration needs Sentinel with {{ \App\Actions\Node\DispatchWorkloadDeployment::FILES_CAPABILITY }} on the server of the database. A deploy with a configuration fails until then.
                </x-callout>
            @endunless
            @if (! $canViewContent)
                <x-forms.input label="Custom {{ $type->label() }} configuration" disabled value="Hidden (needs the Read secrets level)" />
            @else
                <form wire:submit="saveConfig" class="application-settings-form flex flex-col gap-4">
                    <x-forms.textarea id="databaseConfig" label="Custom {{ $type->label() }} configuration" rows="10" monospace
                        canGate="update" :canResource="$workload"
                        :helper="$configHelper" />
                    @can('update', $workload)
                        <div class="flex justify-end">
                            <x-forms.button type="submit" wire:target="saveConfig" isHighlighted>Save</x-forms.button>
                        </div>
                    @endcan
                </form>
            @endif
        </x-application.settings-section>
    @endif

    @if ($type->supportsInitScripts())
        <x-application.settings-section id="database-init-scripts-section" title="Initialization scripts" flush
            description="Run SQL or shell files in order when PostgreSQL creates a new data directory. They do not run on a database with data.">
            <x-slot:actions>
                @can('update', $workload)
                    @if ($canViewContent)
                        <x-modal-input title="New initialization script" :closeOutside="false" :wireIgnore="false">
                            <x-slot:content>
                                <button type="button" class="button button-highlighted">
                                    <x-reicon name="plus" class="size-3.5" />
                                    Add script
                                </button>
                            </x-slot:content>
                            <form wire:submit="addInitScript" class="application-settings-form flex flex-col gap-4">
                                <x-forms.input id="newScriptFilename" label="Filename" placeholder="01_create_test_db.sql" required
                                    helper="Mounted at {{ \App\Models\NodeWorkload::INIT_SCRIPTS_PATH }}/&lt;filename&gt;. Letters, digits, _, . and -." />
                                <x-forms.textarea id="newScriptContent" label="Content" rows="12" monospace
                                    placeholder="CREATE DATABASE test;" required />
                                <div class="flex justify-end pt-2">
                                    <x-forms.button type="submit" isHighlighted>Add script</x-forms.button>
                                </div>
                            </form>
                        </x-modal-input>
                    @endif
                @endcan
            </x-slot:actions>
            @unless ($supported)
                <div class="px-4 pt-4">
                    <x-callout type="warning" title="Upgrade Sentinel to use init scripts">
                        Init scripts need Sentinel with {{ \App\Actions\Node\DispatchWorkloadDeployment::FILES_CAPABILITY }} on the server of the database.
                    </x-callout>
                </div>
            @endunless
            <div class="divide-y divide-neutral-200 dark:divide-border-subtle">
                @if (! $canViewContent)
                    <x-empty title="Hidden (needs the Read secrets level)"
                        description="Initialization scripts can contain credentials." />
                @else
                    @forelse ($initScripts as $key => $script)
                        <form wire:key="cluster-init-script-{{ $key }}" wire:submit="saveInitScript('{{ $key }}')"
                            class="application-settings-form flex flex-col gap-4 px-4 py-4">
                            <x-forms.input id="initScripts.{{ $key }}.filename" label="Filename" required canGate="update"
                                :canResource="$workload" />
                            <x-forms.textarea id="initScripts.{{ $key }}.content" label="Content" rows="8" monospace required
                                canGate="update" :canResource="$workload" />
                            @can('update', $workload)
                                <div class="flex justify-end gap-2">
                                    <x-modal-confirmation class="!w-auto shrink-0" title="Delete initialization script?" buttonTitle="Delete"
                                        isErrorButton canGate="update" :canResource="$workload"
                                        submitAction="removeInitScript('{{ $key }}')" :actions="[
                                            'The script is deleted from Coolify, and the next deployment no longer mounts it.',
                                            'Data that it created stays in the database.',
                                        ]" :confirmWithPassword="false" :confirmWithText="false"
                                        step2ButtonText="Delete script" />
                                    <x-forms.button type="submit" isHighlighted>Save</x-forms.button>
                                </div>
                            @endcan
                        </form>
                    @empty
                        <x-empty title="No initialization scripts"
                            description="Add a SQL file to run when PostgreSQL creates its data directory." />
                    @endforelse
                @endif
            </div>
        </x-application.settings-section>
    @endif
</div>
