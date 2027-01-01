@php
    $rowScope = $isSharedVariable ? 'shared' : (data_get($env, 'is_preview') ? 'preview' : 'production');
    $rowScopeLabel = $isSharedVariable ? str($type)->headline() : ($rowScope === 'preview' ? 'Preview' : 'Production');
    $canUpdate = auth()->user()?->can('update', $this->env) ?? false;
    $canDelete = auth()->user()?->can('delete', $this->env) ?? false;
    $canEditValue = $canUpdate && !$isLocked && !$isDisabled && !$isValueHidden;
    $showValueType = !$is_redis_credential && !$isMagicVariable;
    $showInterpolation = !$is_redis_credential && !$isMagicVariable && !$isSharedVariable;
    $showBuildtime = !$is_redis_credential && !$isMagicVariable && !$isSharedVariable;
    $showRuntime = !$is_redis_credential && !$isMagicVariable && !$isSharedVariable;
    $showFileSecret = $showRuntime && data_get($env, 'resourceable_type') === \App\Models\NodeWorkload::class;
    $showContainers = !$isSharedVariable && !$isMagicVariable && $this->composeServiceNames !== [];
    $savedContainers = $showContainers ? ($env->compose_services ?? []) : [];
    $staleContainers = $showContainers ? $this->staleComposeServices : [];
    $staleContainersWarning = match (true) {
        $staleContainers === [] => null,
        count($staleContainers) === count($savedContainers) => 'No container gets this variable: '.implode(', ', $staleContainers).' '.(count($staleContainers) === 1 ? 'is' : 'are').' not in the Compose file.',
        default => 'Not used by: '.implode(', ', $staleContainers).' (not in the Compose file).',
    };
    $isSelectable = $selectable && $canUpdate && $showBuildtime && $showRuntime;
@endphp
<div class="env-table-item" data-env-key="{{ $env->key }}"
    @if ($isSharedVariable) :style="`order: ${sharedSort === 'alphabetical' ? {{ $tableAlphabeticalOrder }} : {{ $tableCreationOrder }}}`" @endif
    x-show="(typeof envFilter === 'undefined' || envFilter === 'all' || envFilter === '{{ $rowScope }}')
        && (typeof sharedSearch === 'undefined' || @js(mb_strtolower($env->key . ' ' . ($comment ?? '') . ' ' . $rowScopeLabel)).includes(sharedSearch.trim().toLowerCase()))">
    <div class="data-table-row {{ $isSharedVariable ? 'env-table-grid-shared' : 'env-table-grid' }} {{ ! $isSharedVariable && ! $showEnvironmentType ? 'env-table-grid-no-type' : '' }} {{ $selectable ? 'env-table-grid-selectable' : '' }}">
        @if ($selectable)
            @if ($isSelectable)
                <x-table.checkbox label="Select {{ $env->key }}" data-env-select-id="{{ $env->id }}"
                    x-bind:checked="isSelected({{ $env->id }})" x-on:change="toggleSelected({{ $env->id }})" />
            @else
                <span></span>
            @endif
        @endif
        <div class="flex min-w-0 items-center gap-2">
            @if ($isLocked)
                <svg class="size-3.5 shrink-0 text-neutral-400 dark:text-fg-faint" viewBox="0 0 24 24"
                    xmlns="http://www.w3.org/2000/svg">
                    <g fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"
                        stroke-width="2">
                        <path d="M5 13a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v6a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2v-6z" />
                        <path d="M11 16a1 1 0 1 0 2 0a1 1 0 0 0-2 0m-3-5V7a4 4 0 1 1 8 0v4" />
                    </g>
                </svg>
            @endif
            <button type="button" data-env-name-trigger
                class="env-key-label min-w-0 truncate text-left font-mono text-[13px] text-black dark:text-fg"
                title="{{ $env->key }}"
                @click="$el.closest('.data-table-row').querySelector('[data-env-settings-trigger]').click()">
                {{ $env->key }}
            </button>
            @if (! $isSharedVariable && filled($comment))
                <x-helper :helper="e($comment)" />
            @endif
            @if ($is_really_required)
                <span class="table-badge table-badge-danger shrink-0">Required</span>
            @endif
            @if ($configValueMissing)
                <span class="table-badge table-badge-danger shrink-0" title="coolify.json requires this value. Set it here, then deploy.">Needs a value</span>
            @elseif ($configForm)
                <span class="table-badge shrink-0" title="Set by coolify.json">coolify.json</span>
            @endif
            @if ($sameAsProduction)
                <span class="table-badge shrink-0"
                    title="This preview variable has the production value: an unchanged copy of the production variable, or the same value. Change the value to give previews their own value.">Production value</span>
            @endif
            @if ($composeInfo)
                <span class="table-badge shrink-0"
                    title="Used by Compose services: {{ implode(', ', $composeInfo['services']) }}">Used by Compose</span>
            @endif
            @if ($staleContainersWarning)
                <span class="table-badge table-badge-warning shrink-0" title="{{ $staleContainersWarning }}">Missing container</span>
            @elseif ($savedContainers !== [])
                <span class="table-badge min-w-0 truncate" title="Only these containers get this variable: {{ implode(', ', $savedContainers) }}">{{ implode(', ', $savedContainers) }}</span>
            @endif
        </div>
        @if (! $isSharedVariable)
            @if ($isMagicVariable)
                <span class="env-managed-desktop data-table-cell-check">
                    <svg xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="2"
                        stroke="currentColor" class="size-4">
                        <path stroke-linecap="round" stroke-linejoin="round" d="m4.5 12.75 6 6 9-13.5" />
                    </svg>
                </span>
            @else
                <span class="env-managed-desktop data-table-cell-dash">-</span>
            @endif
        @endif
        @if ($showEnvironmentType)
            <div class="env-type-desktop text-[13px] text-neutral-500 dark:text-fg-dim">{{ $rowScopeLabel }}</div>
        @endif
        @if ($isSharedVariable)
            <div class="min-w-0 truncate text-[13px] text-neutral-500 dark:text-fg-dim"
                @if ($comment) title="{{ $comment }}" @endif>
                {{ $comment ?: '-' }}
            </div>
        @endif
        @if ($isSharedVariable)
            @if ($is_multiline)
                <span class="data-table-cell-check">
                    <svg xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="2"
                        stroke="currentColor" class="size-4">
                        <path stroke-linecap="round" stroke-linejoin="round" d="m4.5 12.75 6 6 9-13.5" />
                    </svg>
                </span>
            @else
                <span class="data-table-cell-dash">-</span>
            @endif
        @else
            @foreach ([$is_literal, $is_multiline, $is_buildtime && !$is_redis_credential, $is_runtime && !$is_redis_credential] as $flag)
                @if ($flag)
                    <span class="data-table-cell-check">
                        <svg xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="2"
                            stroke="currentColor" class="size-4">
                            <path stroke-linecap="round" stroke-linejoin="round" d="m4.5 12.75 6 6 9-13.5" />
                        </svg>
                    </span>
                @else
                    <span class="data-table-cell-dash">-</span>
                @endif
            @endforeach
        @endif
        <div class="flex items-center justify-end gap-0.5 justify-self-end">
            @if ($this->connectLink)
                <a href="{{ $this->connectLink }}" class="icon-button shrink-0"
                    title="Connect {{ $key }} to resources" aria-label="Connect {{ $key }} to resources">
                    <x-reicon name="link" class="size-3.5" />
                </a>
            @endif
            @if (! $isLocked && ! $isValueHidden)
                <x-copy-button resolve="$wire.copyValue()" label="Copy value" />
            @endif
            {{-- Open modal immediately (Alpine); decrypt value in a follow-up Livewire request. --}}
            <x-modal-input title="Edit environment variable" :closeOutside="false" :wireIgnore="false"
                wireOpen="editorOpen"
                @environment-variable-updated.window="if ($event.detail.envId === {{ (int) $env->id }}) modalOpen = false">
                <x-slot:content>
                    <button type="button" wire:click="loadValues" data-env-settings-trigger class="icon-button shrink-0"
                        title="Edit environment variable" aria-label="Edit environment variable">
                        <x-reicon name="settings" class="size-3.5" />
                    </button>
                </x-slot:content>

                <form wire:submit="submit" class="flex w-full flex-col gap-4"
                    x-data="{ isMultiline: $wire.entangle('is_multiline') }">
                    <div class="grid items-end gap-4 sm:grid-cols-2">
                        <x-forms.input id="key" label="Name" :required="$is_redis_credential"
                            :disabled="!$canEditValue || $is_redis_credential || $composeInfo !== null" />
                        <x-forms.input id="comment" label="Comment" placeholder="Optional note"
                            helper="Add a note to document what this environment variable is used for." maxlength="256"
                            :disabled="!$canUpdate" />
                    </div>

                    <div>
                        @if ($isValueHidden)
                            <div class="w-full">
                                <label for="{{ $this->getId() }}-hidden-value" class="mb-1 flex items-center gap-1 text-sm font-medium">Value</label>
                                <input id="{{ $this->getId() }}-hidden-value" disabled type="text" value="Hidden (only admins can view)"
                                    class="input w-full italic !text-neutral-500 dark:!text-neutral-500" />
                            </div>
                        @elseif ($isLocked)
                            <x-forms.input id="newLockedValue" type="password" label="Value" :copyable="false"
                                placeholder="Hidden after locking. Enter a new value to replace it."
                                helper="The locked value cannot be shown. Leave this empty to keep it."
                                :disabled="!$canUpdate || $isDisabled" />
                        @else
                            {{-- Multiline: same shell while loading/loaded to avoid layout jump. --}}
                            <div x-show="isMultiline" x-cloak wire:key="env-show-value-multiline-{{ $env->id }}"
                                class="w-full">
                                <label class="mb-1 flex items-center gap-1 text-sm font-medium">
                                    Value
                                    @if ($is_redis_credential)
                                        <x-highlighted text="*" />
                                    @endif
                                </label>
                                @if (!$valuesLoaded)
                                    <div class="input flex min-h-24 w-full items-start py-2 text-neutral-500 dark:text-fg-dim"
                                        aria-busy="true">
                                        <x-loading text="Loading value..." />
                                    </div>
                                @else
                                    <x-forms.textarea id="value" aria-label="Value" class="font-sans" :required="$is_redis_credential"
                                        :disabled="!$canEditValue" spellcheck />
                                @endif
                            </div>

                            {{-- Single-line: keep one label + control shell so label/input gap never changes. --}}
                            <div x-show="!isMultiline" class="w-full"
                                wire:key="env-show-value-single-{{ $env->id }}">
                                <label class="mb-1 flex items-center gap-1 text-sm font-medium">
                                    Value
                                    @if ($is_redis_credential)
                                        <x-highlighted text="*" />
                                    @endif
                                </label>
                                <div class="relative">
                                    @if (!$valuesLoaded)
                                        <x-forms.input loading loadingText="Loading value..."
                                            defaultClass="input input-with-password-toggle" />
                                    @else
                                        <x-forms.env-var-input id="value" aria-label="Value" type="password"
                                            canGate="manageEnvironment" :canResource="$this->resource"
                                            :required="$is_redis_credential" :disabled="!$canEditValue"
                                            :placeholder="$composeInfo['default'] ?? null"
                                            :availableVars="$isSharedVariable ? [] : $this->availableSharedVariables"
                                            :hasVaultSource="$this->hasSecretManagerSource()"
                                            :projectUuid="$this->sharedVariableScopes['project']?->uuid"
                                            :environmentUuid="$this->sharedVariableScopes['environment']?->uuid"
                                            :serverUuid="$this->sharedVariableScopes['server']?->uuid" />
                                    @endif
                                </div>
                            </div>
                        @endif
                        {{-- Keep tip mounted during value load so layout does not jump when decrypt finishes. --}}
                        @if (!$isSharedVariable && !$isValueHidden && !$isLocked)
                            <div x-cloak x-show="!isMultiline" wire:key="env-show-value-tip-{{ $env->id }}"
                                class="mt-1.5 text-xs text-neutral-500 dark:text-fg-faint">
                                Tip: Type <span
                                    class="font-mono text-coollabs dark:text-brand-light">{{ '{{' }}</span> to reference
                                a shared environment variable
                            </div>
                        @endif
                    </div>

                    @if ($legacyEscapingChangesValue)
                        <x-callout type="warning" title="Old escaping">
                            This variable was saved before Coolify passed exact values, so the container gets a
                            changed value (for example, with extra backslashes or quotes). To pass the exact value,
                            delete this variable and add it again, then restart. If a database already uses this
                            value as a password, update the password in the database too.
                        </x-callout>
                    @endif

                    @if ($is_shared)
                        <x-forms.input disabled type="password" id="real_value" label="Resolved value" />
                    @endif
                    @if ($composeInfo)
                        <x-callout type="info" title="Used by Docker Compose">
                            Used by: {{ implode(', ', $composeInfo['services']) }}.
                            @if ($composeInfo['default'] !== null)
                                Compose default: <span class="font-mono">{{ $composeInfo['default'] }}</span>.
                            @endif
                            @if ($composeInfo['default'] !== null && !$composeInfo['required'] && $canEditValue && !$isLocked)
                                <x-forms.button type="button" wire:click="useComposeDefault">
                                    Use Compose default
                                </x-forms.button>
                            @endif
                            @if ($composeInfo['required'])
                                Compose requires this variable to have a value.
                            @endif
                        </x-callout>
                    @endif

                    @if ($showContainers)
                        <fieldset class="flex flex-col gap-2">
                            <legend class="mb-2 flex items-center gap-1.5 text-sm text-black dark:text-fg">
                                Containers
                                <x-helper helper="The containers that get this variable, at runtime and during the build. A ${VARIABLE} reference in the Compose file works in every container." />
                            </legend>
                            <div class="rounded-lg border border-neutral-200 p-1 dark:border-white/[0.08]">
                                <x-forms.checkbox id="allContainers" label="All containers" fullWidth live
                                    :disabled="! $canUpdate" />
                                @unless ($allContainers)
                                    <div class="ml-4 border-l border-neutral-200 pl-1 dark:border-white/[0.08]">
                                        @foreach ([...$this->composeServiceNames, ...$staleContainers] as $containerName)
                                            <x-forms.checkbox id="compose_services_{{ $loop->index }}" fullWidth
                                                :label="in_array($containerName, $staleContainers, true) ? e($containerName).' <span class=\'text-warning\'>(not in the Compose file)</span>' : e($containerName)"
                                                :domValue="$containerName" wire:model="compose_services"
                                                wire:key="compose-service-{{ $env->uuid }}-{{ $containerName }}"
                                                :disabled="! $canUpdate" />
                                        @endforeach
                                    </div>
                                @endunless
                            </div>
                            @error('compose_services')
                                <p class="text-xs text-error">{{ $message }}</p>
                            @enderror
                            @if ($staleContainersWarning)
                                <x-callout type="warning" title="Missing container">
                                    {{ $staleContainersWarning }} Remove {{ count($staleContainers) === 1 ? 'it' : 'them' }} from Containers, or add the service to the Compose file again.
                                </x-callout>
                            @endif
                        </fieldset>
                    @endif

                    @if ($showValueType || $showInterpolation || $showBuildtime || $showRuntime)
                        <div
                            class="grid gap-4 border-t border-neutral-200 pt-4 dark:border-white/[0.07] sm:grid-cols-2">
                            @if ($showValueType)
                                <x-forms.listbox id="is_multiline" htmlId="{{ $this->getId() }}-is_multiline" label="Value type" :live="true" :options="[
                                    ['value' => false, 'label' => 'Single line'],
                                    ['value' => true, 'label' => 'Multiline'],
                                ]"
                                    :disabled="! $canUpdate" />
                            @endif
                            @if ($showInterpolation)
                                <x-forms.listbox id="is_literal" htmlId="{{ $this->getId() }}-is_literal" label="Interpolation" :options="[
                                    ['value' => false, 'label' => 'Interpolate $VARIABLES'],
                                    ['value' => true, 'label' => 'Literal (keep $ characters as-is)'],
                                ]"
                                    helper="Literal means $VARIABLES in the value is kept as the actual characters '$VARIABLES' instead of being resolved from another variable. Useful when your value contains a $ sign."
                                    :disabled="! $canUpdate" />
                            @endif
                            @if ($showBuildtime)
                                <x-forms.listbox id="is_buildtime" htmlId="{{ $this->getId() }}-is_buildtime" label="Build time" :options="[
                                    ['value' => true, 'label' => 'Available during build (a change needs a rebuild)'],
                                    ['value' => false, 'label' => 'Not available during build'],
                                ]"
                                    :helper="$showFileSecret
                                        ? 'Make this variable available during the build. A locked variable or a secret file is a build secret: a Dockerfile reads it only with RUN --mount=type=secret,id=NAME, and it is never a build arg or in the image. Every other variable is a build arg, which ARG reads and which can stay in the image history.'
                                        : 'Make this variable available during the Docker build process. Useful for build secrets and dependencies.<br><br>A change to a build-time variable needs a new build, because the variable can change the image. A restart cannot apply it. Select <b>Not available during build</b> when only the running application reads the variable. Then a restart applies a change.'"
                                    :disabled="! $canUpdate" />
                            @endif
                            @if ($showRuntime)
                                <x-forms.listbox id="is_runtime" htmlId="{{ $this->getId() }}-is_runtime" label="Runtime" :options="[
                                    ['value' => true, 'label' => 'Available in the container'],
                                    ['value' => false, 'label' => 'Not available in the container'],
                                ]" helper="Make this variable available in the running container at runtime."
                                    :disabled="! $canUpdate" />
                            @endif
                            @if ($showFileSecret)
                                <x-forms.listbox id="is_file_secret" label="Delivery" :live="true" :options="[
                                    ['value' => false, 'label' => 'Environment variable'],
                                    ['value' => true, 'label' => 'File in /run/secrets'],
                                ]"
                                    helper="A file is safer for passwords and keys: the value is not in the environment of the container, so child processes, crash reports, and container details do not show it. The application reads /run/secrets/NAME. Takes effect after the next deploy."
                                    :disabled="! $canUpdate" />
                            @endif
                        </div>
                    @endif

                    @if ($showFileSecret && $is_file_secret)
                        <div class="grid gap-4 sm:grid-cols-3" data-secret-file-owner>
                            <x-forms.input id="secret_file_uid" label="Owner UID" placeholder="0" inputmode="numeric"
                                helper="The user ID that owns /run/secrets/{{ $env->key }}. Empty means root (0). Use the user ID of the image, for example 999 for postgres, so that only this user can read a file with mode 0400."
                                :disabled="! $canUpdate" />
                            <x-forms.input id="secret_file_gid" label="Group GID" placeholder="0" inputmode="numeric"
                                helper="The group ID of the file. Empty means root (0)."
                                :disabled="! $canUpdate" />
                            <x-forms.input id="secret_file_mode" label="Mode" placeholder="0444"
                                helper="The octal permission bits of the file, for example 0400. Empty means 0444: every user in the container can read the file. Some programs refuse a key file that the group or other users can read, for example SSH and the ssl_key_file of PostgreSQL. Set the owner and 0400 or 0600 for such a file. Takes effect after the next deploy."
                                :disabled="! $canUpdate" />
                        </div>
                    @endif

                    @if ($showFileSecret && $is_buildtime && ($isLocked || $is_file_secret))
                        <x-callout type="info" title="Build secret">
                            The build gets this variable only as a secret mount. Read it in a Dockerfile with
                            <code>RUN --mount=type=secret,id={{ $env->key }} cat /run/secrets/{{ $env->key }}</code>.
                            An <code>ARG</code> does not receive it.
                        </x-callout>
                    @endif

                    @if (!$isSharedVariable)
                        <x-environment-variable-warning :problematic-variables="$problematicVariables" />
                    @endif

                    @if ($canUpdate || $canDelete)
                        <div
                            class="flex flex-wrap items-center justify-between gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.07]">
                            <div data-environment-variable-delete-action>
                                @if ($canDelete)
                                    @if (!$isMagicVariable)
                                        <x-modal-confirmation title="Confirm Environment Variable Deletion?" isErrorButton
                                            buttonTitle="Delete" submitAction="delete"
                                            :actions="['The selected environment variable will be permanently deleted.']"
                                            confirmationText="{{ $key }}"
                                            confirmationLabel="Please confirm the execution of the actions by entering the Environment Variable Name below"
                                            shortConfirmationLabel="Environment Variable Name" :confirmWithPassword="false"
                                            step2ButtonText="Permanently Delete" />
                                    @endif
                                @endif
                            </div>
                            <div class="ml-auto flex flex-wrap gap-2" data-environment-variable-update-actions>
                                @if ($this->connectLink)
                                    <a href="{{ $this->connectLink }}" class="button" title="Add this variable to resources, and see which resources use it">
                                        <x-reicon name="link" class="size-3.5" />
                                        Connect to resources
                                    </a>
                                @endif
                                @if ($canUpdate && !$isLocked && !$isMagicVariable)
                                    <div wire:key="env-lock-action-{{ $env->id }}">
                                        <x-modal-confirmation title="Lock Environment Variable?" buttonTitle="Lock"
                                            submitAction="lock"
                                            :actions="['The value will be hidden. You cannot see or copy it again.', 'You can still replace the value with a new one, but you cannot unlock the variable.']"
                                            :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Lock" />
                                    </div>
                                @endif
                                @if ($canUpdate && !$isDisabled)
                                    <fieldset wire:key="env-submit-{{ $env->id }}-{{ $this->hasUnsavedLiveFields() ? 'changed' : 'saved' }}"
                                        @unless ($this->hasUnsavedLiveFields()) disabled wire:dirty.attr.remove="disabled" @endunless>
                                        <x-forms.button type="submit" isHighlighted wire:target="submit">
                                            Update variable
                                        </x-forms.button>
                                    </fieldset>
                                @endif
                            </div>
                        </div>
                    @endif
                </form>
            </x-modal-input>
        </div>
    </div>
</div>
