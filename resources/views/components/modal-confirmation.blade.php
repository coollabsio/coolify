@props([
    'title' => 'Are you sure?',
    'isErrorButton' => false,
    'isHighlightedButton' => false,
    'buttonTitle' => 'Confirm Action',
    'buttonFullWidth' => false,
    'customButton' => null,
    'disabled' => false,
    'disabledTooltip' => null,
    'authDisabled' => false,
    'dispatchAction' => false,
    'submitAction' => 'delete',
    'content' => null,
    'checkboxes' => [],
    'actions' => [],
    'warningMessage' => null,
    'confirmWithText' => true,
    'confirmationText' => 'Confirm Deletion',
    'confirmationLabel' => 'Please confirm the execution of the actions by entering the Name below',
    'shortConfirmationLabel' => 'Name',
    'confirmWithPassword' => true,
    // Ask for the password also when the instance turns off two-step confirmation (account security actions).
    'alwaysConfirmPassword' => false,
    'step1ButtonText' => 'Continue',
    'step2ButtonText' => 'Continue',
    'step3ButtonText' => 'Confirm',
    'dispatchEvent' => false,
    'dispatchEventType' => 'success',
    'dispatchEventMessage' => '',
    'ignoreWire' => true,
    'temporaryDisableTwoStepConfirmation' => false,
    // Accepted so that callers' canGate/canResource are not rendered as HTML attributes (the model would leak as JSON).
    'canGate' => null,
    'canResource' => null,
])

@php
    use App\Models\InstanceSettings;
    use Illuminate\View\ComponentSlot;
    // Global setting to disable ALL two-step confirmation (text + password)
    $disableTwoStepConfirmation = data_get(InstanceSettings::get(), 'disable_two_step_confirmation');
    // A name, not aria-labelledby: a random title id changes when Livewire renders the page again, and the
    // dialog then keeps the old id and loses its name.
    $dialogName = trim(preg_replace('/\s+/', ' ', html_entity_decode(strip_tags((string) $title), ENT_QUOTES)));
    $confirmationTextId = 'confirmation-text-'.new_public_id();
    // Skip ONLY the password step (disabled globally, OAuth users, users without a password, or recently confirmed)
    $skipPasswordConfirmation = shouldSkipPasswordConfirmation(! $alwaysConfirmPassword);
    if ($temporaryDisableTwoStepConfirmation) {
        $disableTwoStepConfirmation = false;
        // Password confirmation requirement is not affected by temporary two-step disable
    }
    // When password step is skipped, Step 2 becomes final - change button text from "Continue" to "Confirm"
    $effectiveStep2ButtonText = ($skipPasswordConfirmation && $step2ButtonText === 'Continue') ? 'Confirm' : $step2ButtonText;
    // Prefer a rich HTML button title when callers pass <x-slot:button-title> (ComponentSlot).
    $resolvedButtonTitle = $buttonTitle instanceof ComponentSlot ? $buttonTitle : $buttonTitle;
    // Show a loading state on the trigger button while the submit action runs. With wire:ignore, Livewire
    // cannot update the trigger, so the Alpine `submitting` flag shows the spinner instead.
    $triggerWireTarget = $ignoreWire || $dispatchAction ? '' : $submitAction;
@endphp

<div {{ $attributes }} {{ $ignoreWire ? 'wire:ignore' : '' }} x-data="{
    modalOpen: false,
    step: {{ empty($checkboxes) ? 2 : 1 }},
    initialStep: {{ empty($checkboxes) ? 2 : 1 }},
    finalStep: {{ $confirmWithPassword && !$skipPasswordConfirmation ? 3 : 2 }},
    deleteText: '',
    password: '',
    actions: @js($actions),
    confirmationText: (() => {
        const textarea = document.createElement('textarea');
        textarea.innerHTML = @js($confirmationText);
        return textarea.value;
    })(),
    userConfirmationText: '',
    confirmWithText: @js($confirmWithText && !$disableTwoStepConfirmation),
    confirmWithPassword: @js($confirmWithPassword && !$skipPasswordConfirmation),
    submitAction: @js($submitAction),
    dispatchAction: @js($dispatchAction),
    submitting: false,
    passwordError: '',
    checkboxIds: @js(collect($checkboxes)->pluck('id')->values()->all()),
    selectedActions: @js(collect($checkboxes)->pluck('id')->filter(fn($id) => $this->$id)->values()->all()),
    dispatchEvent: @js($dispatchEvent),
    dispatchEventType: @js($dispatchEventType),
    dispatchEventMessage: @js($dispatchEventMessage),
    disableTwoStepConfirmation: @js($disableTwoStepConfirmation),
    skipPasswordConfirmation: @js($skipPasswordConfirmation),
    // A successful submit already re-rendered the component. Refreshing again
    // after it can hit an ended session, for example after an account deletion.
    resetModal(refresh = true) {
        this.step = this.initialStep;
        this.deleteText = '';
        this.password = '';
        this.submitting = false;
        this.userConfirmationText = '';
        this.selectedActions = @js(collect($checkboxes)->pluck('id')->filter(fn($id) => $this->$id)->values()->all());
        if (refresh) {
            $wire.$refresh();
        }
    },
    step1ButtonText: @js($step1ButtonText),
    step2ButtonText: @js($effectiveStep2ButtonText),
    step3ButtonText: @js($step3ButtonText),
    validatePassword() {
        if (this.confirmWithPassword && !this.password) {
            return 'Password is required.';
        }
        return '';
    },
    submitForm() {
        if (this.confirmWithPassword) {
            this.passwordError = this.validatePassword();
            if (this.passwordError) {
                return Promise.resolve(this.passwordError);
            }
        }
        // The checkboxes are not bound with wire:model, so send their state with the call.
        // Methods that read the properties (for example stop() with $docker_cleanup) get what the user saw.
        this.checkboxIds.forEach(id => $wire.$set(id, this.selectedActions.includes(id), false));
        if (this.dispatchAction) {
            $wire.dispatch(this.submitAction);
            return Promise.resolve(true);
        }

        const { method: methodName, params } = window.parseModalSubmitAction(this.submitAction);

        // Always pass password parameter (empty string if password confirmation is skipped)
        // This ensures consistent method signature for backend Livewire methods
        params.push(this.confirmWithPassword ? this.password : '');

        // Only pass selectedActions if there are checkboxes with selections
        if (this.selectedActions.length > 0) {
            params.push(this.selectedActions);
        }
        return window.callLivewire($wire, methodName, ...params)
            .then(result => {
                if (result === true) {
                    return true;
                } else if (typeof result === 'string') {
                    return result;
                }
            });
    },
    setAction(id, checked) {
        this.selectedActions = this.selectedActions.filter(selectedId => selectedId !== id);
        if (checked) {
            this.selectedActions.push(id);
        }
    }
}"
    @keydown.escape.window="if (modalOpen) { modalOpen = false; resetModal(); }" :class="{ 'z-40': modalOpen }"
    @class([
        // Default to inline-flex so shells with only a programmatic/hidden trigger
        // do not paint a full-width empty block above navigation.
        'relative h-auto max-w-full',
        'flex w-full' => $buttonFullWidth,
        'inline-flex w-auto' => ! $buttonFullWidth,
    ])>
    @if (isset($trigger))
        <div @class([
                'max-w-full',
                'flex w-full min-w-0' => $buttonFullWidth,
                'inline-flex' => ! $buttonFullWidth,
            ])
            @click="modalOpen=true">
            {{ $trigger }}
        </div>
    @elseif ($customButton)
        @if ($buttonFullWidth)
            <x-forms.button @click="modalOpen=true" class="w-full">
                {{ $customButton }}
            </x-forms.button>
        @else
            <x-forms.button @click="modalOpen=true">
                {{ $customButton }}
            </x-forms.button>
        @endif
    @else
        @if ($content)
            <div @class(['w-full min-w-0' => $buttonFullWidth]) @click="modalOpen=true">
                {{ $content }}
            </div>
        @else
            @if ($disabled)
                @if ($buttonFullWidth)
                    <x-forms.button class="w-full" :isError="$isErrorButton" disabled :authDisabled="$authDisabled" :tooltip="$disabledTooltip" wire:target>
                        {{ $resolvedButtonTitle }}
                    </x-forms.button>
                @else
                    <x-forms.button :isError="$isErrorButton" disabled :authDisabled="$authDisabled" :tooltip="$disabledTooltip" wire:target>
                        {{ $resolvedButtonTitle }}
                    </x-forms.button>
                @endif
            @elseif ($isErrorButton)
                @if ($buttonFullWidth)
                    <x-forms.button class="w-full" isError @click="modalOpen=true" wire:target="{{ $triggerWireTarget }}" x-bind:disabled="submitting">
                        @if ($triggerWireTarget === '')
                            <x-loading-on-button x-show="submitting" x-cloak />
                        @endif
                        {{ $resolvedButtonTitle }}
                    </x-forms.button>
                @else
                    <x-forms.button isError @click="modalOpen=true" wire:target="{{ $triggerWireTarget }}" x-bind:disabled="submitting">
                        @if ($triggerWireTarget === '')
                            <x-loading-on-button x-show="submitting" x-cloak />
                        @endif
                        {{ $resolvedButtonTitle }}
                    </x-forms.button>
                @endif
            @elseif($isHighlightedButton)
                @if ($buttonFullWidth)
                    <x-forms.button @click="modalOpen=true" class="flex gap-2 w-full" isHighlighted wire:target="{{ $triggerWireTarget }}" x-bind:disabled="submitting">
                        @if ($triggerWireTarget === '')
                            <x-loading-on-button x-show="submitting" x-cloak />
                        @endif
                        {{ $resolvedButtonTitle }}
                    </x-forms.button>
                @else
                    <x-forms.button @click="modalOpen=true" class="flex gap-2" isHighlighted wire:target="{{ $triggerWireTarget }}" x-bind:disabled="submitting">
                        @if ($triggerWireTarget === '')
                            <x-loading-on-button x-show="submitting" x-cloak />
                        @endif
                        {{ $resolvedButtonTitle }}
                    </x-forms.button>
                @endif
            @else
                @if ($buttonFullWidth)
                    <x-forms.button @click="modalOpen=true" class="flex gap-2 w-full" wire:target="{{ $triggerWireTarget }}" x-bind:disabled="submitting">
                        @if ($triggerWireTarget === '')
                            <x-loading-on-button x-show="submitting" x-cloak />
                        @endif
                        {{ $resolvedButtonTitle }}
                    </x-forms.button>
                @else
                    <x-forms.button @click="modalOpen=true" class="flex gap-2" wire:target="{{ $triggerWireTarget }}" x-bind:disabled="submitting">
                        @if ($triggerWireTarget === '')
                            <x-loading-on-button x-show="submitting" x-cloak />
                        @endif
                        {{ $resolvedButtonTitle }}
                    </x-forms.button>
                @endif
            @endif
        @endif
    @endif
    <template x-teleport="body">
        <div x-show="modalOpen"
            class="fixed inset-0 z-99 flex min-h-full items-center justify-center overflow-y-auto p-4" x-cloak>
            <div x-show="modalOpen" class="absolute inset-0 bg-black/50 backdrop-blur-[2px]"
                x-transition:enter="transition-opacity ease-out duration-200"
                x-transition:enter-start="opacity-0" x-transition:enter-end="opacity-100"
                x-transition:leave="transition-opacity ease-in duration-150"
                x-transition:leave-start="opacity-100" x-transition:leave-end="opacity-0">
            </div>
            <div x-show="modalOpen" x-trap.inert.noscroll="modalOpen"
                role="dialog" aria-modal="true" aria-label="{{ $dialogName }}"
                x-transition:enter="transition ease-out duration-200"
                x-transition:enter-start="opacity-0 scale-95"
                x-transition:enter-end="opacity-100 scale-100"
                x-transition:leave="transition ease-in duration-150"
                x-transition:leave-start="opacity-100 scale-100"
                x-transition:leave-end="opacity-0 scale-95"
                class="application-settings-form application-settings-section relative flex max-h-[calc(100dvh-2rem)] w-full flex-col lg:min-w-[36rem] lg:max-w-2xl"
                style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">
                <header class="flex-nowrap!">
                    <h3 class="min-w-0 flex-1 truncate">{{ $title }}</h3>
                    <button type="button" @click="modalOpen = false; resetModal()" aria-label="Close"
                        class="flex size-7 shrink-0 items-center justify-center rounded-md text-neutral-500 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                        <x-reicon name="x" class="size-4" />
                    </button>
                </header>
                <div class="application-settings-section-body min-h-0 flex-1 overflow-y-auto">
                    @if (!empty($checkboxes))
                        <!-- Step 1: Select actions -->
                        <div x-show="step === 1">
                            @foreach ($checkboxes as $index => $checkbox)
                                <div class="flex justify-between items-center mb-2">
                                    <x-forms.checkbox fullWidth :label="$checkbox['label']" :id="$checkbox['id']"
                                        :domValue="$checkbox['id']" autocomplete="off"
                                        x-on:change="setAction('{{ $checkbox['id'] }}', $event.target.checked)" :checked="$this->{$checkbox['id']}"
                                        x-bind:checked="selectedActions.includes('{{ $checkbox['id'] }}')" />
                                </div>
                            @endforeach

                            <div class="mt-4 flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                                <x-forms.button @click="step++" class="w-auto" isError>
                                    <span x-text="step1ButtonText"></span>
                                </x-forms.button>
                            </div>
                        </div>
                    @endif

                    <!-- Step 2: Confirm deletion -->
                    <div x-show="step === 2">
                        <x-callout type="danger" title="Warning" class="mb-4">
                            {!! $warningMessage ?: 'This operation is permanent and cannot be undone. Please think again before proceeding!' !!}
                        </x-callout>
                        <div class="mb-2 text-[12px] font-medium text-neutral-700 dark:text-fg-dim">The following actions will be performed:</div>
                        <ul class="mb-4 space-y-2">
                            @foreach ($actions as $action)
                                <li class="flex items-start gap-2 text-[12px] leading-5 text-red-600 dark:text-red-400">
                                    <span class="shrink-0" aria-hidden="true">-</span>
                                    <span>{{ $action }}</span>
                                </li>
                            @endforeach
                            @foreach ($checkboxes as $checkbox)
                                {{-- A checkbox can list its own `actions`. They replace its label here. --}}
                                @foreach ($checkbox['actions'] ?? [$checkbox['label']] as $checkboxAction)
                                    <template x-if="selectedActions.includes('{{ $checkbox['id'] }}')">
                                        <li class="flex items-start gap-2 text-[12px] leading-5 text-red-600 dark:text-red-400">
                                            <span class="shrink-0" aria-hidden="true">-</span>
                                            <span>{{ $checkboxAction }}</span>
                                        </li>
                                    </template>
                                @endforeach
                                @if (isset($checkbox['default_warning']))
                                    <template x-if="!selectedActions.includes('{{ $checkbox['id'] }}')">
                                        <li class="flex items-start gap-2 text-[12px] leading-5 text-red-600 dark:text-red-400">
                                            <span class="shrink-0" aria-hidden="true">-</span>
                                            <span>{{ $checkbox['default_warning'] }}</span>
                                        </li>
                                    </template>
                                @endif
                            @endforeach
                        </ul>
                        @if (!$disableTwoStepConfirmation)
                            @if ($confirmWithText)
                                <div class="mb-4">
                                    <h4 class="mb-1 text-[12px] font-semibold">Confirm actions</h4>
                                    <p class="mb-2 text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">{{ $confirmationLabel }}</p>
                                    <div class="relative mb-2" x-data="{ decodedText: confirmationText }">
                                        <div class="relative">
                                            <input type="text" x-model="decodedText" readonly class="input" aria-label="Text to type">
                                            <x-copy-button resolve="decodedText"
                                                class="absolute top-1/2 right-2 -translate-y-1/2" />
                                        </div>
                                    </div>

                                    <label for="{{ $confirmationTextId }}"
                                        class="mt-4 mb-1.5 block text-[12px] font-medium text-neutral-700 dark:text-fg-dim">
                                        {{ $shortConfirmationLabel }}
                                    </label>
                                    <input type="text" id="{{ $confirmationTextId }}" x-model="userConfirmationText" class="input w-full">
                                </div>
                            @endif
                        @endif

                        <div class="mt-4 flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                            @if (!empty($checkboxes))
                                <x-forms.button @click="step--">
                                    Back
                                </x-forms.button>
                            @else
                                <x-forms.button @click="modalOpen = false; resetModal()">
                                    Cancel
                                </x-forms.button>
                            @endif
                            <x-forms.button
                                :showLoadingIndicator="false"
                                x-bind:disabled="submitting || (!disableTwoStepConfirmation && confirmWithText && userConfirmationText !==
                                    confirmationText)"
                                class="w-auto" isError
                                @click="
                                    if (dispatchEvent) {
                                        modalOpen = false;
                                        $nextTick(() => $wire.dispatch(dispatchEventType, dispatchEventMessage));
                                    }
                                    if (confirmWithPassword && !skipPasswordConfirmation) {
                                        step++;
                                    } else {
                                        submitting = true;
                                        modalOpen = false;
                                        $nextTick(() => {
                                            submitForm().then((result) => {
                                                submitting = false;
                                                resetModal(result !== true);
                                            }).catch(() => {
                                                submitting = false;
                                                modalOpen = true;
                                            });
                                        });
                                    }
                                ">
                                <x-loading-on-button x-show="submitting" x-cloak />
                                <span x-text="step2ButtonText"></span>
                            </x-forms.button>
                        </div>
                    </div>

                    <!-- Step 3: Password confirmation -->
                    @if (!$skipPasswordConfirmation)
                        <div x-show="step === 3 && confirmWithPassword">
                            <x-callout type="danger" title="Final Confirmation" class="mb-4">
                                Please enter your password to confirm this destructive action.
                            </x-callout>
                            <div class="flex flex-col gap-2 mb-4">
                                @php
                                    $passwordConfirm = Str::uuid();
                                @endphp
                                <label for="password-confirm-{{ $passwordConfirm }}"
                                    class="block text-sm font-medium text-gray-700 dark:text-gray-300">
                                    Your Password
                                </label>
                                {{-- Add the field when this step shows: password managers do not detect a hidden field that becomes visible. --}}
                                <template x-if="step === 3">
                                    <form @submit.prevent="false" @keydown.enter.prevent>
                                        <input type="text" name="username" autocomplete="username"
                                            value="{{ auth()->user()->email }}" style="display: none;">
                                        <input type="password" id="password-confirm-{{ $passwordConfirm }}"
                                            x-model="password" x-init="$nextTick(() => $el.focus())"
                                            class="w-full input" placeholder="Enter your password"
                                            autocomplete="current-password">
                                    </form>
                                </template>
                                <p x-show="passwordError" x-text="passwordError" class="mt-1 text-sm text-red-500">
                                </p>
                                @error('password')
                                    <p class="mt-1 text-sm text-red-500">{{ $message }}</p>
                                @enderror
                            </div>

                            <div class="mt-4 flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                                <x-forms.button @click="step--">
                                    Back
                                </x-forms.button>
                                <x-forms.button :showLoadingIndicator="false"
                                    x-bind:disabled="!password || submitting" class="w-auto" isError
                                    @click="
                                    if (dispatchEvent) {
                                        $wire.dispatch(dispatchEventType, dispatchEventMessage);
                                    }
                                    submitting = true;
                                    modalOpen = false;
                                    $nextTick(() => {
                                        submitForm().then((result) => {
                                            submitting = false;
                                            if (result === true) {
                                                resetModal(false);
                                            } else {
                                                modalOpen = true;
                                                passwordError = result;
                                                password = '';
                                            }
                                        }).catch(() => {
                                            submitting = false;
                                            modalOpen = true;
                                        });
                                    });
                                    ">
                                    <x-loading-on-button x-show="submitting" x-cloak />
                                    <span x-text="step3ButtonText"></span>
                                </x-forms.button>
                            </div>
                        </div>
                    @endif
                </div>
            </div>
        </div>
    </template>
</div>
