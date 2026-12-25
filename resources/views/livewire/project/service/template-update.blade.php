<div>
    <div class="application-settings-workspace flex flex-col gap-6">
        @if ($this->template === null)
            <x-application.settings-section title="Template"
                helper="Review and adopt changes from the latest version of this one-click template.">
                <x-empty size="sm" title="No template linked"
                    description="This service is not linked to a known one-click template, so there is nothing to compare.">
                    <x-slot:icon>
                        <x-reicon name="layers" class="size-8" />
                    </x-slot:icon>
                </x-empty>
            </x-application.settings-section>
        @else
            {{-- Status and dismiss --}}
            <x-application.settings-section title="Template"
                helper="Review and adopt changes from the latest version of this one-click template.">
                @if ($this->updateAvailable)
                    <x-slot:actions>
                        <x-forms.button wire:click="dismiss" canGate="update" :canResource="$service">
                            Dismiss update
                        </x-forms.button>
                    </x-slot:actions>
                @endif

                <div class="flex flex-col gap-3">
                    <div class="flex flex-wrap items-center gap-2">
                        @if ($this->updateAvailable)
                            <x-status-badge label="Update available" type="warning" />
                        @else
                            <x-status-badge label="Up to date" type="success" />
                        @endif
                        @if ($this->latestUpdatedAt)
                            <span class="text-[13px] text-neutral-500 dark:text-fg-dim">
                                Latest template version: {{ $this->latestUpdatedAt }}
                            </span>
                        @endif
                    </div>

                    @if ($this->updateAvailable)
                        <x-callout type="info" title="A newer template version is available">
                            Cherry-pick the changes in review mode, or switch to edit mode to adjust the compose by
                            hand. Redeploy the service afterwards for the changes to take effect.
                        </x-callout>
                    @endif
                </div>
            </x-application.settings-section>

            @if (! $this->showsCompose)
                <x-application.settings-section title="Compose">
                    <p class="text-[13px] text-neutral-500 dark:text-fg-dim">You need write access on this service to see its Compose file.</p>
                </x-application.settings-section>
            @else
            {{-- Compose: review (diff) or edit (inline editor) --}}
            <x-application.settings-section title="Compose"
                helper="Review the template's changes hunk by hunk, or edit the compose directly. Environment variables live in the compose, so their changes appear here too.">
                <x-slot:actions>
                    <div class="flex h-9 items-center rounded-lg border border-neutral-200 bg-white p-0.5 dark:border-white/[0.08] dark:bg-white/[0.06]"
                        role="tablist" aria-label="Compose mode">
                        <button type="button" wire:click="setMode('review')" role="tab"
                            aria-selected="{{ $mode === 'review' ? 'true' : 'false' }}" @class([
                                'rounded-md px-2.5 py-1 text-[12px] font-medium transition-colors',
                                'control-selected' => $mode === 'review',
                                'text-neutral-400 hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg' => $mode !== 'review',
                            ])>
                            Review changes
                        </button>
                        <button type="button" wire:click="setMode('edit')" role="tab"
                            aria-selected="{{ $mode === 'edit' ? 'true' : 'false' }}" @class([
                                'rounded-md px-2.5 py-1 text-[12px] font-medium transition-colors',
                                'control-selected' => $mode === 'edit',
                                'text-neutral-400 hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg' => $mode !== 'edit',
                            ])>
                            Edit compose
                        </button>
                    </div>
                </x-slot:actions>

                @php($canUpdate = auth()->user()?->can('update', $service) ?? false)
                @if ($mode === 'review')
                    <div x-data="{
                        hasSelection: false,
                        recompute() { this.hasSelection = this.$root.querySelectorAll('input[type=checkbox]:checked').length > 0; },
                    }" x-init="$nextTick(() => recompute())" @change="recompute()">
                    @forelse ($this->hunks as $hunk)
                        <div @class([
                            'overflow-hidden rounded-lg border border-neutral-200 dark:border-white/[0.08]',
                            'mt-3' => !$loop->first,
                        ])>
                            <div class="border-b border-neutral-200 dark:border-white/[0.08]">
                                <x-forms.checkbox :id="'acceptedHunks.' . $hunk['index']"
                                    label="Change {{ $hunk['index'] + 1 }}" canGate="update"
                                    :canResource="$service" fullWidth />
                            </div>
                            <pre class="overflow-x-auto p-3 font-mono text-xs leading-5">@foreach ($hunk['lines'] as $line)<div @class([
    'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300' => $line['type'] === 'add',
    'bg-red-500/10 text-red-700 dark:text-red-300' => $line['type'] === 'remove',
    'text-neutral-500 dark:text-fg-dim' => $line['type'] === 'context',
])><span class="select-none">{{ $line['type'] === 'add' ? '+' : ($line['type'] === 'remove' ? '-' : ' ') }} </span>{{ $line['text'] }}</div>@endforeach</pre>
                        </div>
                    @empty
                        <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                            Your compose already matches the latest template.
                        </p>
                    @endforelse

                    <div class="mt-4 flex flex-wrap items-center gap-2">
                        <x-forms.button wire:click="apply" canGate="update" :canResource="$service"
                            :disabled="!$this->hasSelectedHunks"
                            x-bind:disabled="{{ $canUpdate ? '!hasSelection' : 'true' }}"
                            :tooltip="$canUpdate ? 'Select at least one change to apply.' : null"
                            isHighlighted>
                            Apply selected changes
                        </x-forms.button>
                        {{-- The modal is wire:ignore, so the key re-renders it when its disabled state changes. --}}
                        <x-modal-confirmation :wire:key="'replace-latest-' . ($this->hasHunks ? 'on' : 'off')"
                            title="Replace with the latest template?" buttonTitle="Replace with latest"
                            submitAction="replaceAll" :actions="[
                                'Your entire compose is replaced with the latest template.',
                                'Your compose customizations are removed.',
                            ]" warningMessage="You can undo this: the History section keeps your current compose." :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Replace"
                            canGate="update" :canResource="$service" :disabled="!$this->hasHunks"
                            :disabledTooltip="$canUpdate ? 'Your compose already matches the latest template.' : null" />
                    </div>
                    </div>
                @else
                    <div class="flex flex-col gap-3" x-data="{
                        original: @js((string) $service->docker_compose_raw),
                        latest: @js((string) $this->latestCompose),
                        get value() { return $wire.editorContent ?? ''; },
                        get isBlank() { return this.value.trim() === ''; },
                        get isCurrent() { return this.value === this.original; },
                        get isLatest() { return this.value === this.latest; },
                    }">
                        <div class="flex flex-wrap items-center justify-between gap-2">
                            <div class="flex items-center gap-3 text-[12px] text-neutral-500 dark:text-fg-dim">
                                <span class="inline-flex items-center gap-1.5">
                                    <span class="size-2 rounded-full bg-neutral-300 dark:bg-white/25"></span>
                                    Left: your current compose (read-only)
                                </span>
                                <span class="inline-flex items-center gap-1.5">
                                    <span class="size-2 rounded-full bg-emerald-500"></span>
                                    Right: editable, saved on apply
                                </span>
                            </div>
                            <div class="flex flex-wrap items-center gap-2">
                                <x-forms.button wire:click="seedFromLatest" canGate="update" :canResource="$service"
                                    x-bind:disabled="{{ $canUpdate ? 'isLatest' : 'true' }}"
                                    :tooltip="$canUpdate ? 'The editor already matches the latest template.' : null">
                                    Reset to latest template
                                </x-forms.button>
                                <x-forms.button wire:click="seedFromCurrent" canGate="update" :canResource="$service"
                                    x-bind:disabled="{{ $canUpdate ? 'isCurrent' : 'true' }}"
                                    :tooltip="$canUpdate ? 'The editor already matches your current compose.' : null">
                                    Discard template changes
                                </x-forms.button>
                            </div>
                        </div>

                        <div class="compose-editor-container min-h-[24rem] overflow-hidden rounded-lg border border-neutral-200 bg-white dark:border-white/[0.10] dark:bg-[#0b0b0c]"
                            style="--editor-height: clamp(24rem, calc(100dvh - 25rem), 48rem)">
                            <x-forms.monaco-editor id="editorContent" name="editorContent" language="yaml"
                                :readonly="! $canUpdate" autofocus="" diff
                                :original="(string) $service->docker_compose_raw" />
                        </div>

                        <div class="flex flex-wrap items-center gap-2">
                            <x-forms.button wire:click="applyEditor" canGate="update" :canResource="$service"
                                x-bind:disabled="{{ $canUpdate ? 'isBlank || isCurrent' : 'true' }}"
                                :tooltip="$canUpdate ? 'Edit the compose to apply a change.' : null" isHighlighted>
                                Apply compose
                            </x-forms.button>
                            <span class="text-[12px] text-neutral-500 dark:text-fg-dim">
                                Saved as your compose after a YAML check. Redeploy for it to take effect.
                            </span>
                        </div>
                    </div>
                @endif
            </x-application.settings-section>

            {{-- Revision history --}}
            <x-application.settings-section title="History"
                helper="Your compose before each of the last {{ \App\Models\ServiceTemplateRevision::KEEP }} template changes or restores. Restoring keeps the current compose in the history, so you can undo it.">
                @forelse ($this->revisions as $revision)
                    <details wire:key="template-revision-{{ $revision->id }}" @class([
                        'group overflow-hidden rounded-lg border border-neutral-200 dark:border-white/[0.08]',
                        'mt-3' => !$loop->first,
                    ])>
                        <summary class="flex cursor-pointer list-none items-center justify-between gap-3 px-3 py-2 text-[13px]">
                            <span class="inline-flex min-w-0 items-center gap-2">
                                <x-reicon name="chevron-down" class="size-3.5 shrink-0 -rotate-90 transition-transform group-open:rotate-0" />
                                <span class="truncate" title="{{ $revision->created_at }}">
                                    Before the change {{ $revision->created_at->diffForHumans() }}
                                </span>
                            </span>
                            <x-modal-confirmation title="Restore this compose?" buttonTitle="Restore"
                                submitAction="restoreRevision({{ $revision->id }})" :actions="[
                                    'Your current compose is replaced with this version.',
                                ]" warningMessage="You can undo this: the History section keeps your current compose." :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Restore"
                                canGate="update" :canResource="$service" />
                        </summary>
                        <pre class="max-h-96 overflow-auto border-t border-neutral-200 p-3 font-mono text-xs leading-5 text-neutral-600 dark:border-white/[0.08] dark:text-fg-dim">{{ $revision->docker_compose_raw }}</pre>
                    </details>
                @empty
                    <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                        No template changes applied yet.
                    </p>
                @endforelse
            </x-application.settings-section>
            @endif
        @endif
    </div>
</div>
