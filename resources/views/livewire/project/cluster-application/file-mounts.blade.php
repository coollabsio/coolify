{{-- The Files tab of the Persistent storage card (partials/storage). The Add mount menu of the card opens the add modal with the open-file-mount-modal event. --}}
<div>
    @can('update', $workload)
        @if ($canViewContent)
            <x-modal-input title="Add file mount" :closeOutside="false" :wireIgnore="false"
                x-on:open-file-mount-modal.window="modalOpen = true">
                <x-slot:content></x-slot:content>
                <form wire:submit="addFileMount" class="application-settings-form flex flex-col gap-4">
                    <p class="text-[13px] leading-5 text-neutral-500 dark:text-fg-dim">
                        @if ($writesCompose)
                            Coolify adds the file to this service in the Compose file of the stack, writes it on the server, and mounts it inside the container.
                        @else
                            Coolify writes the file on the server and mounts it inside the container.
                        @endif
                    </p>
                    <x-forms.input id="newPath" label="Destination Path" placeholder="/etc/nginx/conf.d/default.conf" required
                        helper="An absolute file path inside the container, not inside a volume, and not below /proc, /sys, /dev, or /run/secrets." />
                    @unless ($writesCompose)
                        <x-forms.input id="newMode" label="Mode" placeholder="0644"
                            helper="Optional. 3 or 4 octal digits. The default is 0644." />
                    @endunless
                    <x-forms.textarea id="newContent" label="Content" rows="12" monospace
                        helper="At most 1 MiB." />
                    <div class="flex justify-end pt-2">
                        <x-forms.button type="submit" isHighlighted>Add file</x-forms.button>
                    </div>
                </form>
            </x-modal-input>
        @endif
    @endcan

    @unless ($supported)
        <div class="px-4 pt-4">
            <x-callout type="warning" title="Upgrade Sentinel to use file mounts">
                File mounts need Sentinel with {{ \App\Actions\Node\DispatchWorkloadDeployment::FILES_CAPABILITY }} on every server of the resource. A deploy with file mounts fails until then.
            </x-callout>
        </div>
    @endunless

    @if ($composeFromGit && collect($fileMounts)->contains('compose', true))
        <div class="px-4 pt-4">
            <x-callout type="info" title="Files from the Compose file in Git">
                This stack reads its Compose file from the repository. To change these files, change the file in the repository.
            </x-callout>
        </div>
    @endif

    @if ($fileMounts !== [])
        <div class="data-table w-full">
            <div class="data-table-header file-mounts-table-grid">
                <span>Destination Path</span>
                <span>Mode</span>
                <span>Status</span>
                <span class="text-right">Actions</span>
            </div>
            @foreach ($fileMounts as $key => $mount)
                @php($editable = ! ($mount['compose'] && $composeFromGit))
                <div class="env-table-item" wire:key="cluster-file-mount-{{ $key }}">
                    <x-modal-input :title="$mount['path']" :wireIgnore="false" :closeEvent="false"
                        :contentClicks="$canViewContent" isLarge>
                        <x-slot:content>
                            <div @class([
                                'data-table-row file-mounts-table-grid text-[13px] text-neutral-700 dark:text-fg-dim',
                                'cursor-pointer' => $canViewContent,
                            ])>
                                <div class="min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Destination Path</span>
                                    <span class="block min-w-0 truncate text-[13px] font-medium text-neutral-950 dark:text-fg"
                                        title="{{ $mount['path'] }}">{{ $mount['path'] }}</span>
                                </div>
                                <div class="min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Mode</span>
                                    <span class="block min-w-0 truncate text-[13px] text-neutral-950 dark:text-fg">{{ $mount['mode'] !== '' ? $mount['mode'] : '0644' }}</span>
                                </div>
                                <div class="flex min-w-0 flex-wrap items-center gap-1.5">
                                    @if ($mount['compose'])
                                        <span class="table-badge" data-tooltip="This file is in the Compose file of the stack." data-tooltip-wrap>Compose</span>
                                    @endif
                                    @if (! $canViewContent)
                                        <span class="table-badge" data-tooltip="Needs the Read secrets level." data-tooltip-wrap>Content hidden</span>
                                    @endif
                                </div>
                                <div class="flex items-center justify-end" @click.stop>
                                    @if ($editable && auth()->user()->can('update', $workload))
                                        <x-table.row-actions label="File mount actions">
                                            @if ($canViewContent)
                                                <x-table.row-action @click="modalOpen = true">Edit</x-table.row-action>
                                            @endif
                                            <x-slot:danger>
                                                <x-modal-confirmation buttonFullWidth title="Remove file mount?"
                                                    canGate="update" :canResource="$workload"
                                                    submitAction="removeFileMount('{{ $key }}')" :actions="[
                                                        'The next deployment no longer mounts '.$mount['path'].'.',
                                                        $mount['compose'] ? 'It is removed from the Compose file of the stack.' : 'Its content is deleted from Coolify.',
                                                    ]" :confirmWithPassword="false" :confirmWithText="false"
                                                    step2ButtonText="Remove file mount">
                                                    <x-slot:trigger>
                                                        <x-table.row-action>Remove</x-table.row-action>
                                                    </x-slot:trigger>
                                                </x-modal-confirmation>
                                            </x-slot:danger>
                                        </x-table.row-actions>
                                    @else
                                        <span class="data-table-cell-dash">-</span>
                                    @endif
                                </div>
                            </div>
                        </x-slot:content>
                        @if ($canViewContent)
                            <form wire:submit="saveFileMount('{{ $key }}')" class="application-settings-form flex flex-col gap-4">
                                <div class="grid gap-4 lg:grid-cols-[minmax(0,1fr)_8rem]">
                                    <x-forms.input id="fileMounts.{{ $key }}.path" label="Destination Path" required
                                        canGate="update" :canResource="$workload" :readonly="! $editable" />
                                    @unless ($mount['compose'])
                                        <x-forms.input id="fileMounts.{{ $key }}.mode" label="Mode" placeholder="0644"
                                            canGate="update" :canResource="$workload" />
                                    @endunless
                                </div>
                                <x-forms.textarea id="fileMounts.{{ $key }}.content" label="Content" rows="16" monospace
                                    canGate="update" :canResource="$workload" :readonly="! $editable" />
                                @if ($editable && auth()->user()->can('update', $workload))
                                    <div class="flex justify-end">
                                        <x-forms.button type="submit" isHighlighted>Save</x-forms.button>
                                    </div>
                                @endif
                            </form>
                        @endif
                    </x-modal-input>
                </div>
            @endforeach
        </div>
    @else
        <x-empty size="sm" title="No file mounts configured" description="Switch tabs or add a file mount."
            icon-name="file" />
    @endif
</div>
