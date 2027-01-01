@php($statusTypes = ['ready' => 'success', 'missing' => 'error', 'not created' => 'neutral', 'unknown' => 'neutral'])

<div class="flex flex-col gap-6">
    <x-callout type="info" title="Volumes come from the Compose file">
        @if ($stack->hasGitSource())
            This stack reads its Compose file from the repository. To add or remove a volume, change the file in the repository.
        @else
            To add or remove a volume, edit the Compose file, or click <span class="font-medium">Manage storage</span> of a service. Both change the Compose file.
        @endif
    </x-callout>
    @foreach ($services as $service)
        <x-application.settings-section :id="'storage-service-'.$service['uuid']" :title="str($service['service'])->headline()" :flush="true"
            helper="The volume mounts of this service, from the Compose file."
            wire:key="cluster-stack-storage-{{ $service['uuid'] }}">
            <x-slot:actions>
                <a class="button" {{ wireNavigate() }} href="{{ $service['storageHref'] }}">Manage storage</a>
            </x-slot:actions>
            @if ($service['mounts'] !== [])
                <div class="data-table w-full">
                    <div class="data-table-header volumes-table-grid-readonly">
                        <span>Storage Name</span>
                        <span>Destination Path</span>
                        <span>Status</span>
                    </div>
                    @foreach ($service['mounts'] as $mount)
                        <div class="env-table-item" wire:key="cluster-stack-storage-{{ $service['uuid'] }}-{{ md5($mount['name'].'|'.$mount['path']) }}">
                            <div class="data-table-row volumes-table-grid-readonly text-[13px] text-neutral-700 dark:text-fg-dim">
                                <div class="volumes-cell-name min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Storage Name</span>
                                    <x-forms.input aria-label="Storage Name" :value="$mount['name']" readonly />
                                </div>
                                <div class="volumes-cell-dest min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Destination Path</span>
                                    <x-forms.input aria-label="Destination Path" :value="$mount['path']" readonly />
                                </div>
                                <div class="flex min-w-0 flex-wrap items-center gap-1.5">
                                    @if ($mount['shared'])
                                        <span class="table-badge" data-tooltip="Other services of the stack mount this volume too." data-tooltip-wrap>Shared</span>
                                    @endif
                                    @if ($mount['readOnly'])
                                        <span class="table-badge">Read-only</span>
                                    @endif
                                    @if (! $mount['shared'] && ! $mount['readOnly'])
                                        <span class="data-table-cell-dash">-</span>
                                    @endif
                                </div>
                            </div>
                        </div>
                    @endforeach
                </div>
            @else
                <x-empty size="sm" title="No storage found" description="This service has no volume mounts."
                    icon-name="storages" />
            @endif
        </x-application.settings-section>
    @endforeach

    @if ($volumes !== [])
        <x-application.settings-section id="cluster-stack-volumes" title="Shared volumes" :flush="true"
            helper="Volumes that several services of this stack mount. A shared volume lives on one server: every service that mounts it runs there, and moving one of them moves all of them with the data.">
            <div class="data-table w-full">
                <div class="data-table-header file-mounts-table-grid">
                    <span>Storage Name</span>
                    <span>Server</span>
                    <span>Status</span>
                    <span class="text-right">Actions</span>
                </div>
                @foreach ($volumes as $volume)
                    <div class="env-table-item" wire:key="cluster-stack-volume-{{ $volume['uuid'] }}">
                        <div class="data-table-row file-mounts-table-grid text-[13px] text-neutral-700 dark:text-fg-dim">
                            <div class="min-w-0">
                                <span class="volumes-mobile-label volumes-field-label">Storage Name</span>
                                <span class="block min-w-0 truncate text-[13px] font-medium text-neutral-950 dark:text-fg"
                                    title="{{ $volume['name'] }}">{{ $volume['name'] }}</span>
                                @forelse ($volume['mounts'] as $mount)
                                    <span class="block truncate text-xs text-neutral-500 dark:text-fg-dim">
                                        {{ $mount['service'] }}: <span class="font-mono">{{ $mount['path'] }}</span>{{ $mount['readOnly'] ? ' (read-only)' : '' }}
                                    </span>
                                @empty
                                    <span class="block text-xs text-neutral-500 dark:text-fg-dim">No service mounts this volume.</span>
                                @endforelse
                            </div>
                            <div class="min-w-0">
                                <span class="volumes-mobile-label volumes-field-label">Server</span>
                                <span class="block min-w-0 truncate">{{ $volume['server'] ?? '-' }}</span>
                            </div>
                            <div class="flex min-w-0 flex-wrap items-center gap-1.5">
                                @if ($volume['receiving'])
                                    <x-status-badge status="Moving" type="warning" pulse />
                                @else
                                    <x-status-badge :status="str($volume['status'])->ucfirst()" :type="$statusTypes[$volume['status']] ?? 'neutral'" />
                                @endif
                            </div>
                            <div class="flex items-center justify-end">
                                @if ($volume['mounts'] === [])
                                    @can('update', $stack)
                                        <x-table.row-actions label="Volume actions">
                                            <x-slot:danger>
                                                <x-modal-confirmation buttonFullWidth title="Delete volume data?"
                                                    canGate="update" :canResource="$stack"
                                                    submitAction="deleteVolume('{{ $volume['uuid'] }}')" :actions="[
                                                        'The data of this volume is permanently deleted on '.($volume['server'] ?? 'its server').'.',
                                                        'Retained copies on other servers are deleted too.',
                                                    ]" :confirmWithPassword="false" confirmationText="{{ $volume['name'] }}"
                                                    confirmationLabel="Enter the volume name to confirm" shortConfirmationLabel="Volume name"
                                                    step2ButtonText="Delete data">
                                                    <x-slot:trigger>
                                                        <x-table.row-action>Delete data</x-table.row-action>
                                                    </x-slot:trigger>
                                                </x-modal-confirmation>
                                            </x-slot:danger>
                                        </x-table.row-actions>
                                    @else
                                        <span class="data-table-cell-dash">-</span>
                                    @endcan
                                @else
                                    <span class="data-table-cell-dash">-</span>
                                @endif
                            </div>
                        </div>
                    </div>
                @endforeach
            </div>
        </x-application.settings-section>
    @endif
</div>
