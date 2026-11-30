<div>
    <x-application.settings-section id="cluster-application-file-mounts" title="File mounts" :flush="$fileMounts !== []"
        helper="A file with content that Coolify writes on the server and mounts into the container, for example a configuration file. The next deploy applies a change. Host paths and directories cannot be mounted. Use a volume for data.">
        <x-slot:actions>
            @can('update', $workload)
                @if ($canViewContent)
                    <x-modal-input title="Add file mount" :closeOutside="false" :wireIgnore="false">
                        <x-slot:content>
                            <button type="button" class="button button-highlighted">
                                <x-reicon name="plus" class="size-3.5" />
                                Add file mount
                            </button>
                        </x-slot:content>
                        <form wire:submit="addFileMount" class="application-settings-form flex flex-col gap-4">
                            <x-forms.input id="newPath" label="Path" placeholder="/etc/nginx/conf.d/default.conf" required
                                helper="An absolute file path inside the container, not inside a volume, and not below /proc, /sys, /dev, or /run/secrets." />
                            <x-forms.input id="newMode" label="Mode" placeholder="0644"
                                helper="Optional. 3 or 4 octal digits. The default is 0644." />
                            <x-forms.textarea id="newContent" label="Content" rows="12" monospace
                                helper="At most 1 MiB." />
                            <div class="flex justify-end pt-2">
                                <x-forms.button type="submit" isHighlighted>Save</x-forms.button>
                            </div>
                        </form>
                    </x-modal-input>
                @endif
            @endcan
        </x-slot:actions>

        @unless ($supported)
            <div class="px-4 pt-4">
                <x-callout type="warning" title="Upgrade Sentinel to use file mounts">
                    File mounts need Sentinel with {{ \App\Actions\Node\DispatchWorkloadDeployment::FILES_CAPABILITY }} on every server of the resource. A deploy with file mounts fails until then.
                </x-callout>
            </div>
        @endunless

        @if ($fileMounts !== [])
            <div class="data-table w-full divide-y divide-neutral-200 dark:divide-border-subtle">
                @foreach ($fileMounts as $key => $mount)
                    <form wire:key="cluster-file-mount-{{ $key }}" wire:submit="saveFileMount('{{ $key }}')"
                        class="application-settings-form flex flex-col gap-4 px-4 py-4">
                        <div class="grid gap-4 lg:grid-cols-[minmax(0,1fr)_8rem]">
                            <x-forms.input id="fileMounts.{{ $key }}.path" label="Path" required canGate="update"
                                :canResource="$workload" :disabled="! $canViewContent" />
                            <x-forms.input id="fileMounts.{{ $key }}.mode" label="Mode" placeholder="0644" canGate="update"
                                :canResource="$workload" :disabled="! $canViewContent" />
                        </div>
                        @if ($canViewContent)
                            <x-forms.textarea id="fileMounts.{{ $key }}.content" label="Content" rows="8" monospace
                                canGate="update" :canResource="$workload" />
                        @else
                            <x-forms.input label="Content" disabled value="Hidden (needs the Read secrets level)" />
                        @endif
                        @can('update', $workload)
                            <div class="flex justify-end gap-2">
                                <x-modal-confirmation class="!w-auto shrink-0" title="Remove file mount?" buttonTitle="Remove"
                                    isErrorButton canGate="update" :canResource="$workload"
                                    submitAction="removeFileMount('{{ $key }}')" :actions="[
                                        'The next deployment no longer mounts '.$mount['path'].'.',
                                        'Its content is deleted from Coolify.',
                                    ]" :confirmWithPassword="false" :confirmWithText="false"
                                    step2ButtonText="Remove file mount" />
                                @if ($canViewContent)
                                    <x-forms.button type="submit" isHighlighted>Save</x-forms.button>
                                @endif
                            </div>
                        @endcan
                    </form>
                @endforeach
            </div>
        @else
            <x-empty size="sm" title="No file mounts"
                description="Add a file to mount configuration into the container." icon-name="storages" />
        @endif
    </x-application.settings-section>
</div>
