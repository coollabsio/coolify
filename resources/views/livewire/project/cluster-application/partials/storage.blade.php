@php
    $volumeCount = count($volumes);
    $hasStorage = $volumeCount > 0 || $fileMountCount > 0;
    $initialTab = $volumeCount === 0 && $fileMountCount > 0 ? 'files' : 'volumes';
    $statusTypes = ['ready' => 'success', 'missing' => 'error', 'not created' => 'neutral', 'unknown' => 'neutral'];
    $canAddVolume = ! $multipleServers && ! $stackFromGit;
    $canAddFile = auth()->user()?->can('viewSensitive', $workload) ?? false;
    $tabs = [
        'volumes' => ['label' => 'Volumes', 'count' => $volumeCount],
        'files' => ['label' => 'Files', 'count' => $fileMountCount],
    ];
    $tabButtonBase = 'h-7 rounded-md px-2.5 text-[12px] font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-40';
    $tabButtonActive = 'bg-white text-black shadow-sm ring-1 ring-neutral-200 dark:bg-white/[0.09] dark:text-fg dark:ring-white/[0.08]';
    $tabButtonInactive = 'text-neutral-500 hover:text-black dark:text-fg-faint dark:hover:text-fg';
@endphp

<div class="flex flex-col gap-6">
    <div x-data="{ storageTab: @js($initialTab) }">
        <x-application.settings-section id="storage-mounts-section" title="Persistent storage" :flush="true"
            helper="A volume keeps its data when the container is replaced. It lives on one server, and the application can run only there. Moving the application copies the data to the new server.<br><br><span class='font-bold dark:text-warning'>With a writable volume, a redeploy stops the old container before the new one starts, so the application is unavailable for a short time.</span> Without one, the new container starts next to the old one and gets the traffic when it is healthy.<br><br>A file mount is a file with content that Coolify writes on the server and mounts into the container. The next deploy applies a change.">
            <x-slot:actions>
                @can('update', $workload)
                    @if ($canAddVolume || $canAddFile)
                        <div x-data="{ dropdownOpen: false }" class="relative" @click.outside="dropdownOpen = false">
                            <x-forms.button class="button-highlighted" @click="dropdownOpen = !dropdownOpen"
                                aria-haspopup="menu" x-bind:aria-expanded="dropdownOpen">
                                <x-reicon name="plus" class="size-3.5" />
                                Add mount
                                <x-reicon name="chevron-down" class="size-3 opacity-55" />
                            </x-forms.button>

                            <div x-show="dropdownOpen" x-cloak role="menu" x-transition.origin.top.left
                                class="listbox-panel left-0! right-auto! z-[90]! w-52! min-w-52! sm:left-auto! sm:right-0!">
                                @if ($canAddVolume)
                                    <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                                        @click="storageTab = 'volumes'; dropdownOpen = false; $dispatch('open-volume-mount-modal')">
                                        <x-reicon name="storages" class="size-3.5 shrink-0 opacity-70" />
                                        Volume mount
                                    </button>
                                @endif
                                @if ($canAddFile)
                                    <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                                        @click="storageTab = 'files'; dropdownOpen = false; $dispatch('open-file-mount-modal')">
                                        <x-reicon name="file" class="size-3.5 shrink-0 opacity-70" />
                                        File mount
                                    </button>
                                @endif
                            </div>
                        </div>
                    @endif
                @endcan

                @if ($hasStorage)
                    <div class="inline-flex items-center gap-0.5 rounded-lg bg-neutral-100 p-1 dark:bg-white/[0.04]">
                        @foreach ($tabs as $tab => $meta)
                            <button type="button" @disabled($meta['count'] === 0) @click="storageTab = @js($tab)"
                                :class="storageTab === @js($tab) ? @js($tabButtonActive) : @js($tabButtonInactive)"
                                class="{{ $tabButtonBase }} inline-flex items-center gap-1.5">
                                {{ $meta['label'] }} ({{ $meta['count'] }})
                            </button>
                        @endforeach
                    </div>
                @endif
            </x-slot:actions>

            @can('update', $workload)
                @if ($canAddVolume)
                    <x-modal-input title="Add volume mount" :closeOutside="false" :wireIgnore="false"
                        x-on:open-volume-mount-modal.window="modalOpen = true">
                        <x-slot:content></x-slot:content>
                        <form wire:submit="addVolume" class="application-settings-form flex flex-col gap-4">
                            <p class="text-[13px] leading-5 text-neutral-500 dark:text-fg-dim">
                                @if ($workload->node_stack_id !== null)
                                    Mount a volume inside the container. Coolify adds it to this service in the Compose file of the stack. Deploy the stack to mount it.
                                @else
                                    Mount a volume inside the container. Redeploy the application to mount it.
                                @endif
                            </p>
                            <x-forms.input id="newVolumeName" label="Name" placeholder="data" required
                                helper="A label for this volume in Coolify." />
                            <x-forms.input id="newVolumeMountPath" label="Destination Path" placeholder="/data" required
                                helper="An absolute path inside the container." />
                            <div class="flex justify-end pt-2">
                                <x-forms.button type="submit" isHighlighted>Add volume</x-forms.button>
                            </div>
                        </form>
                    </x-modal-input>
                @endif
            @endcan

            @if ($stackFromGit)
                <div class="px-4 pt-4">
                    <x-callout type="info" title="Volumes come from the Compose file in Git">
                        This stack reads its Compose file from the repository. To add a volume, change the file in the repository.
                    </x-callout>
                </div>
            @endif

            @if ($multipleServers)
                <div class="px-4 pt-4">
                    <x-callout type="warning" title="The application runs more than one replica">
                        A volume lives on one server and has one writer. Set the replicas to 1 to add a volume.
                    </x-callout>
                </div>
            @endif

            @unless ($hasStorage)
                <x-empty size="sm" title="No persistent storage"
                    description="Add a volume or file mount to preserve data between deployments." icon-name="storages" />
            @endunless

            {{-- The panes stay in the page when they are empty: the Files pane holds the add modal of file mounts. --}}
            <div @class(['hidden' => ! $hasStorage])>
                <div x-show="storageTab === 'volumes'" @if ($initialTab !== 'volumes') style="display: none" @endif>
                    @if ($volumeCount > 0)
                        <div class="data-table w-full">
                            {{-- The grid of v4 with its extra column, here for Placement. --}}
                            <div class="data-table-header volumes-table-grid-with-pr">
                                <span>Storage Name</span>
                                <span>Destination Path</span>
                                <span>Placement</span>
                                <span class="volumes-col-backup text-center">Backup</span>
                                <span class="volumes-col-actions text-right">Actions</span>
                            </div>

                            @foreach ($volumes as $volume)
                                <div class="env-table-item" wire:key="cluster-application-volume-{{ $volume['uuid'] }}">
                                    <div class="data-table-row volumes-table-grid-with-pr text-[13px] text-neutral-700 dark:text-fg-dim">
                                        <div class="volumes-cell-name min-w-0">
                                            <span class="volumes-mobile-label volumes-field-label">Storage Name</span>
                                            <x-forms.input aria-label="Storage Name" :value="$volume['name']" readonly />
                                            @if ($volume['sharedWith'] !== null)
                                                <span class="block truncate text-xs text-neutral-500 dark:text-fg-dim"
                                                    title="A volume of the stack. Every service that mounts it runs on its server and moves with it.">
                                                    Shared with: {{ $volume['sharedWith'] === [] ? 'no other service' : implode(', ', $volume['sharedWith']) }}
                                                </span>
                                            @endif
                                        </div>

                                        <div class="volumes-cell-dest min-w-0">
                                            <span class="volumes-mobile-label volumes-field-label">Destination Path</span>
                                            <x-forms.input aria-label="Destination Path" :value="$volume['mountPath']" readonly />
                                            @if ($volume['readOnly'])
                                                <span class="mt-1 block text-xs text-neutral-500 dark:text-fg-dim">Read-only</span>
                                            @endif
                                        </div>

                                        {{-- The server of the volume. The state shows only when it is not ready. --}}
                                        <div class="volumes-col-pr flex min-w-0 items-center gap-1.5 text-xs">
                                            <span class="volumes-mobile-label volumes-field-label">Placement</span>
                                            @if ($volume['server'] !== null)
                                                <span class="min-w-0 truncate" title="Server">{{ $volume['server'] }}</span>
                                            @endif
                                            @if ($volume['detached'])
                                                <x-status-badge status="Removed" type="warning" />
                                            @elseif ($volume['receiving'])
                                                <x-status-badge status="Moving" type="warning" pulse />
                                            @elseif ($volume['status'] === 'not created')
                                                <x-status-badge status="Not created" title="Coolify creates this volume on a server at the next deployment." />
                                            @elseif ($volume['status'] !== 'ready')
                                                <x-status-badge :status="str($volume['status'])->ucfirst()" :type="$statusTypes[$volume['status']] ?? 'neutral'" />
                                            @endif
                                        </div>

                                        <div class="volumes-col-backup flex items-center justify-center gap-1.5">
                                            <span class="volumes-mobile-label volumes-field-label">Backup</span>
                                            @if ($volume['backupUrl'])
                                                <a href="{{ $volume['backupUrl'] }}" {{ wireNavigate() }}
                                                    class="table-badge table-badge-success underline-offset-2 hover:underline"
                                                    title="Volume backup is enabled" aria-label="Backups are saved to S3">S3</a>
                                            @else
                                                <span class="data-table-cell-dash">-</span>
                                            @endif
                                        </div>

                                        <div class="volumes-col-actions volumes-cell-actions flex flex-nowrap items-center justify-end gap-1.5">
                                            @can('update', $workload)
                                                <x-table.row-actions label="Storage actions">
                                                    @unless ($volume['detached'])
                                                        <x-table.row-action :href="$volume['backupUrl'] ?? $backupsUrl">Backup</x-table.row-action>
                                                    @endunless
                                                    <x-slot:danger>
                                                        @if ($volume['detached'])
                                                            <x-modal-confirmation buttonFullWidth title="Delete volume data?"
                                                                canGate="update" :canResource="$workload"
                                                                submitAction="deleteVolumeData('{{ $volume['uuid'] }}')" :actions="[
                                                                    'The data of this volume is permanently deleted on '.($volume['server'] ?? 'its server').'.',
                                                                    'Retained copies on other servers are deleted too.',
                                                                ]" :confirmWithPassword="false" confirmationText="{{ $volume['name'] }}"
                                                                confirmationLabel="Enter the volume name to confirm" shortConfirmationLabel="Volume name"
                                                                step2ButtonText="Delete data">
                                                                <x-slot:trigger>
                                                                    <x-table.row-action>Delete data</x-table.row-action>
                                                                </x-slot:trigger>
                                                            </x-modal-confirmation>
                                                        @else
                                                            <x-modal-confirmation buttonFullWidth title="Remove volume?"
                                                                canGate="update" :canResource="$workload"
                                                                submitAction="removeVolume('{{ $volume['uuid'] }}')" :actions="$volume['sharedWith'] !== null ? [
                                                                    'The next deployment of this service no longer mounts this volume.',
                                                                    'The other services keep it. Delete it on the stack page once no service mounts it.',
                                                                ] : [
                                                                    'The next deployment no longer mounts this volume.',
                                                                    'Its data stays on the server until you delete it.',
                                                                ]" :confirmWithPassword="false" :confirmWithText="false"
                                                                step2ButtonText="Remove volume">
                                                                <x-slot:trigger>
                                                                    <x-table.row-action>Remove</x-table.row-action>
                                                                </x-slot:trigger>
                                                            </x-modal-confirmation>
                                                        @endif
                                                    </x-slot:danger>
                                                </x-table.row-actions>
                                            @else
                                                <span class="data-table-cell-dash">-</span>
                                            @endcan
                                        </div>
                                    </div>
                                </div>
                            @endforeach
                        </div>
                    @else
                        <x-empty size="sm" title="No volumes configured" description="Switch tabs or add a volume mount."
                            icon-name="storages" />
                    @endif
                </div>

                <div x-show="storageTab === 'files'" @if ($initialTab !== 'files') style="display: none" @endif>
                    <livewire:project.cluster-application.file-mounts :workload="$workload"
                        wire:key="cluster-application-file-mounts-{{ $workload->uuid }}" />
                </div>
            </div>
        </x-application.settings-section>
    </div>

    @if ($retainedCopies !== [])
        <x-application.settings-section id="cluster-application-retained-copies" title="Retained copies" flush
            helper="The data that stayed on the previous server after a move. Coolify deletes it automatically after the date shown.">
            <div class="data-table w-full">
                <div class="data-table-header grid-cols-[minmax(0,1fr)_minmax(0,8rem)_9rem_7rem]">
                    <span>Volume</span>
                    <span>Server</span>
                    <span>Deleted after</span>
                    <span class="text-right">Actions</span>
                </div>
                @foreach ($retainedCopies as $copy)
                    <div wire:key="cluster-application-volume-copy-{{ $copy['uuid'] }}" class="env-table-item">
                        <div class="data-table-row grid-cols-[minmax(0,1fr)_minmax(0,8rem)_9rem_7rem] py-2! text-[13px] text-neutral-700 dark:text-fg-dim">
                            <span class="min-w-0 truncate text-[13px] text-black dark:text-fg" title="{{ $copy['mountPath'] }}">{{ $copy['volume'] }}</span>
                            <span class="min-w-0 truncate text-[12px]">{{ $copy['server'] ?? '-' }}</span>
                            <span class="text-[12px]" title="{{ $copy['deleteAfter']?->toIso8601String() }}">{{ $copy['deleteAfter']?->diffForHumans() ?? '-' }}</span>
                            <div class="flex items-center justify-end">
                                @can('update', $workload)
                                    <x-table.row-actions label="Retained copy actions">
                                        <x-slot:danger>
                                            <x-modal-confirmation buttonFullWidth title="Delete retained copy?"
                                                canGate="update" :canResource="$workload"
                                                submitAction="deleteVolumeCopy('{{ $copy['uuid'] }}')" :actions="[
                                                    'The copy of this volume on '.($copy['server'] ?? 'the previous server').' is permanently deleted.',
                                                    'The volume that the application uses is not changed.',
                                                ]" :confirmWithPassword="false" :confirmWithText="false"
                                                step2ButtonText="Delete copy">
                                                <x-slot:trigger>
                                                    <x-table.row-action>Delete now</x-table.row-action>
                                                </x-slot:trigger>
                                            </x-modal-confirmation>
                                        </x-slot:danger>
                                    </x-table.row-actions>
                                @else
                                    <span class="data-table-cell-dash">-</span>
                                @endcan
                            </div>
                        </div>
                    </div>
                @endforeach
            </div>
        </x-application.settings-section>
    @endif
</div>
