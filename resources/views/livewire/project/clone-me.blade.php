<div>
    <x-slot:title>{{ data_get_str($project, 'name')->limit(10) }} > Clone | Coolify</x-slot>
    <div class="w-full max-w-none">
        <header class="mb-5">
            <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">{{ $environment->name }}</h1>
            <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                Clone this environment inside {{ $project->name }}
            </p>
        </header>

        <div class="flex flex-col gap-6">
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Clone environment</h2>
                    <p>Copy every resource from {{ $environment->name }} to a new project or environment.</p>
                </div>
            </div>
            <div class="application-settings-section-body">
                @if ($omittedSources)
                    <x-callout type="warning" title="The clone will omit these secret manager sources" class="mb-4">
                        <ul class="list-disc pl-4">
                            @foreach ($omittedSources as $source)
                                <li>{{ $source }}</li>
                            @endforeach
                        </ul>
                        The clone keeps the variable references. Link replacement sources before deployment.
                    </x-callout>
                @endif
                <div class="max-w-md">
                    <x-forms.input required id="newName" label="New name" />
                </div>
                <div class="mt-4 max-w-md">
                    <x-forms.checkbox id="cloneVolumeData" live label="Clone volume data"
                        helper="Copies the data of the persistent volumes to the clones. Running source resources are stopped while the data is copied and started again afterwards." />
                </div>
            </div>
        </section>

        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Destination</h2>
                    <p>Choose the server and Docker network that will receive the cloned resources.</p>
                </div>
            </div>
            <div class="application-settings-section-body p-0!">
                @php
                    $destinationCount = $servers->sum(
                        fn ($server) => $server->destinations()->count()
                    );
                @endphp
                <div class="data-table">
                    <div class="data-table-header clone-destinations-table-grid">
                        <span><span class="sr-only">Selected</span></span>
                        <span>Server</span>
                        <span>Network</span>
                    </div>
                    @foreach ($servers->sortBy('id') as $server)
                        @foreach ($server->destinations() as $destination)
                            <button type="button"
                                wire:click="selectServer('{{ $server->id }}', '{{ $destination->uuid }}')"
                                @class([
                                    'data-table-row clone-destinations-table-grid w-full border-b border-neutral-200 text-left last:border-b-0 dark:border-white/[0.06]',
                                    'bg-coollabs/5 dark:bg-brand/[0.08]' => $selectedDestination === $destination->uuid,
                                ])>
                                <span @class([
                                    'flex size-4 items-center justify-center rounded-full border',
                                    'border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white' => $selectedDestination === $destination->uuid,
                                    'border-neutral-300 dark:border-white/[0.15]' => $selectedDestination !== $destination->uuid,
                                ])>
                                    @if ($selectedDestination === $destination->uuid)
                                        <span class="size-1.5 rounded-full bg-current"></span>
                                    @endif
                                </span>
                                <span class="truncate text-[12px] font-semibold text-black dark:text-fg">
                                    {{ $server->name }}
                                </span>
                                <span class="truncate font-mono text-[11px] text-neutral-600 dark:text-fg-dim">
                                    {{ $destination->name }}
                                </span>
                            </button>
                        @endforeach
                    @endforeach
                    <div
                        class="flex min-h-11 items-center border-t border-neutral-200 px-4 text-[11px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                        {{ $destinationCount }} {{ Str::plural('destination', $destinationCount) }}
                    </div>
                </div>
            </div>
        </section>

        <section class="application-settings-section">
            @php
                $resourceCount = $environment->applications->count()
                    + $environment->databases()->count()
                    + $environment->services->count();
            @endphp
            <div class="application-settings-section-header">
                <div>
                    <h2>Resources</h2>
                    <p>{{ $resourceCount }} {{ Str::plural('resource', $resourceCount) }} will be cloned.</p>
                </div>
            </div>
            <div class="application-settings-section-body p-0!">
                <div class="data-table">
                    <div class="data-table-header clone-resources-table-grid">
                        <span>Name</span>
                        <span>Type</span>
                        <span>Description</span>
                    </div>
                    @foreach ($environment->applications->sortBy('name') as $application)
                        <div
                            class="data-table-row clone-resources-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.06]">
                            <div class="truncate text-[12px] font-semibold text-black dark:text-fg">
                                {{ $application->name }}
                            </div>
                            <div><x-status-badge status="Application" type="neutral" /></div>
                            <div class="truncate text-[11px] text-neutral-600 dark:text-fg-dim">
                                {{ $application->description ?: '-' }}
                            </div>
                        </div>
                    @endforeach
                    @foreach ($environment->databases()->sortBy('name') as $database)
                        <div
                            class="data-table-row clone-resources-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.06]">
                            <div class="truncate text-[12px] font-semibold text-black dark:text-fg">
                                {{ $database->name }}
                            </div>
                            <div><x-status-badge status="Database" type="neutral" /></div>
                            <div class="truncate text-[11px] text-neutral-600 dark:text-fg-dim">
                                {{ $database->description ?: '-' }}
                            </div>
                        </div>
                    @endforeach
                    @foreach ($environment->services->sortBy('name') as $service)
                        <div
                            class="data-table-row clone-resources-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.06]">
                            <div class="truncate text-[12px] font-semibold text-black dark:text-fg">
                                {{ $service->name }}
                            </div>
                            <div><x-status-badge status="Service" type="neutral" /></div>
                            <div class="truncate text-[11px] text-neutral-600 dark:text-fg-dim">
                                {{ $service->description ?: '-' }}
                            </div>
                        </div>
                    @endforeach
                    <div
                        class="flex min-h-11 items-center border-t border-neutral-200 px-4 text-[11px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                        {{ $resourceCount }} {{ Str::plural('resource', $resourceCount) }}
                    </div>
                </div>
                <div
                    class="flex flex-col gap-2 border-t border-neutral-200 p-4 sm:flex-row sm:justify-end dark:border-white/[0.06]">
                    @if ($cloneVolumeData)
                        @foreach (['environment' => 'Clone to environment', 'project' => 'Clone to project'] as $cloneType => $cloneLabel)
                            <div wire:key="clone-with-volume-data-{{ $cloneType }}">
                                <x-modal-confirmation title="Clone with volume data?" submitAction="clone('{{ $cloneType }}')"
                                    :ignoreWire="false" :confirmWithText="false" :confirmWithPassword="false"
                                    :step2ButtonText="$cloneLabel"
                                    warningMessage="Running source resources are unavailable while their volume data is copied."
                                    :actions="[
                                        'Running source resources are stopped while their volume data is copied.',
                                        'They are started again after the copy, also when the copy fails.',
                                    ]">
                                    <x-slot:trigger>
                                        <x-forms.button isHighlighted :disabled="! filled($selectedDestination)">
                                            {{ $cloneLabel }}
                                        </x-forms.button>
                                    </x-slot:trigger>
                                </x-modal-confirmation>
                            </div>
                        @endforeach
                    @else
                        <x-forms.button isHighlighted wire:click="clone('environment')"
                            :disabled="! filled($selectedDestination)">
                            Clone to environment
                        </x-forms.button>
                        <x-forms.button isHighlighted wire:click="clone('project')"
                            :disabled="! filled($selectedDestination)">
                            Clone to project
                        </x-forms.button>
                    @endif
                </div>
            </div>
        </section>
        </div>
    </div>
</div>
