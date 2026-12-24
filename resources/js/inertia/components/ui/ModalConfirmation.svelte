<!--
    components/modal-confirmation.blade.php: a trigger and a dialog in up to three steps.
    1. Checkboxes (only with `checkboxes`): the optional actions. "Continue" goes to step 2.
    2. Warning, the list of actions, and (unless two-step confirmation is off) the text to type.
    3. Password (only when the password step applies, see below).
    The final step closes the dialog and calls `onsubmit({ password, selectedActions })`, like the Livewire call
    that resources/js/modal-confirmation.js builds from submitAction: `password` is always passed ('' when the
    password step is skipped), `selectedActions` holds the ids of the checked checkboxes. The caller closes over
    the other arguments (submitAction="delete('x', 4)" becomes `onsubmit={(p) => submitConfirmation(url, p, { data: { id: 'x', n: 4 } })}`).
    `onsubmit` returns `true` (done: the dialog resets), a string (the password error: step 3 opens again and
    shows it under the field), or throws (the dialog opens again on the same step).

    The password step applies when `confirmWithPassword` is set and the shared prop `confirmation` does not skip it
    (HandleInertiaRequests: shouldSkipPasswordConfirmation(), so: two-step confirmation is off, the user signs in
    with OAuth or has no password, or confirmed the password recently). `alwaysConfirmPassword` ignores the
    instance setting, for account security actions.

    Endpoint contract (lib/confirmation.ts submitConfirmation() speaks it):
    - Request: JSON `{ password: string, selectedActions: string[], ...data }` with the CSRF header, to a route with
      the `web` middleware. The controller calls `$this->authorize(...)` first, validates its own inputs, then
      `ensurePasswordConfirmation($request->input('password'))` (bootstrap/helpers/shared.php; pass `false` as the
      second argument for an `alwaysConfirmPassword` dialog). It applies the same skip rules and rate limit as
      verifyPasswordConfirmation() of the Livewire components, so the server never trusts the client's skip.
    - Wrong password: ensurePasswordConfirmation() throws a ValidationException, and Laravel answers
      422 `{ "message": "...", "errors": { "password": ["The provided password is incorrect."] } }`.
      The message is shown under the password field.
    - Success: 2xx with JSON `{ "redirect"?: string, "toast"?: { "type": "success", "title": "...", "description"?: "..." } }`
      or 204. The toast is shown, then the page visits `redirect`, or reloads its props.
    - Any other error: an error toast with the first error message, and the dialog opens again.
-->
<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import type { ClassValue } from 'svelte/elements';
    import type { ConfirmationPayload, ConfirmationResult } from '@/lib/confirmation';
    import type { ToastType } from '@/lib/toast';

    export type ConfirmationCheckbox = {
        id: string;
        /** Text. */
        label: string;
        /** Initially checked (the Livewire property of the same name). */
        checked?: boolean;
        /** Listed in step 2 instead of the label when checked. */
        actions?: string[];
        /** Listed in step 2 when not checked (default_warning). */
        defaultWarning?: string;
    };

    export type ModalConfirmationProps = {
        title?: string;
        isErrorButton?: boolean;
        isHighlightedButton?: boolean;
        /** Text, or a snippet for a rich title (<x-slot:button-title>). */
        buttonTitle?: string | Snippet;
        buttonFullWidth?: boolean;
        /** A snippet inside a plain button (customButton). */
        customButton?: Snippet;
        disabled?: boolean;
        disabledTooltip?: string | null;
        authDisabled?: boolean;
        /** A clickable element instead of the button (content slot). */
        content?: Snippet;
        /** A clickable element instead of the button (trigger slot; wins over the others). */
        trigger?: Snippet;
        checkboxes?: ConfirmationCheckbox[];
        actions?: string[];
        /** Text, or a snippet for a warning with markup ({!! $warningMessage !!}). */
        warningMessage?: string | Snippet | null;
        confirmWithText?: boolean;
        confirmationText?: string;
        confirmationLabel?: string;
        shortConfirmationLabel?: string;
        confirmWithPassword?: boolean;
        alwaysConfirmPassword?: boolean;
        step1ButtonText?: string;
        step2ButtonText?: string;
        step3ButtonText?: string;
        /** Shows a toast of `dispatchEventType` with `dispatchEventMessage` on confirm (dispatchEvent). */
        dispatchEvent?: boolean;
        dispatchEventType?: ToastType;
        dispatchEventMessage?: string;
        temporaryDisableTwoStepConfirmation?: boolean;
        /** The trigger button shows the spinner (wire:target of the submit action). */
        loading?: boolean;
        open?: boolean;
        class?: ClassValue;
        onsubmit?: (payload: ConfirmationPayload) => ConfirmationResult | Promise<ConfirmationResult>;
    };
</script>

<script lang="ts">
    import { page } from '@inertiajs/svelte';
    import { tick } from 'svelte';
    import { portal } from '@/lib/portal';
    import { trapFocus } from '@/lib/focusTrap';
    import { easeIn, easeOut, opacity, popover } from '@/lib/transitions';
    import { toast } from '@/lib/toast';
    import Button from './Button.svelte';
    import Callout from './Callout.svelte';
    import Checkbox from './Checkbox.svelte';
    import CopyButton from './CopyButton.svelte';
    import LoadingOnButton from './LoadingOnButton.svelte';
    import Reicon from './Reicon.svelte';

    let {
        title = 'Are you sure?',
        isErrorButton = false,
        isHighlightedButton = false,
        buttonTitle = 'Confirm Action',
        buttonFullWidth = false,
        customButton,
        disabled = false,
        disabledTooltip = null,
        authDisabled = false,
        content,
        trigger,
        checkboxes = [],
        actions = [],
        warningMessage = null,
        confirmWithText = true,
        confirmationText = 'Confirm Deletion',
        confirmationLabel = 'Please confirm the execution of the actions by entering the Name below',
        shortConfirmationLabel = 'Name',
        confirmWithPassword = true,
        alwaysConfirmPassword = false,
        step1ButtonText = 'Continue',
        step2ButtonText = 'Continue',
        step3ButtonText = 'Confirm',
        dispatchEvent = false,
        dispatchEventType = 'success',
        dispatchEventMessage = '',
        temporaryDisableTwoStepConfirmation = false,
        loading = false,
        open = $bindable(false),
        class: className = '',
        onsubmit,
    }: ModalConfirmationProps = $props();

    type SharedConfirmation = { disableTwoStepConfirmation: boolean; skipPassword: boolean; skipPasswordForAccountSecurity: boolean } | null;
    const shared = $derived((page.props as { confirmation?: SharedConfirmation }).confirmation ?? null);
    const userEmail = $derived((page.props as { auth?: { user?: { email?: string } | null } }).auth?.user?.email ?? '');

    // Two-step confirmation off globally skips the typed text and the password; temporaryDisableTwoStepConfirmation keeps the text.
    const disableTwoStepConfirmation = $derived(!temporaryDisableTwoStepConfirmation && !!shared?.disableTwoStepConfirmation);
    const skipPasswordConfirmation = $derived(alwaysConfirmPassword ? !!shared?.skipPasswordForAccountSecurity : !!shared?.skipPassword);
    const needsText = $derived(confirmWithText && !disableTwoStepConfirmation);
    const needsPassword = $derived(confirmWithPassword && !skipPasswordConfirmation);
    // Without the password step, step 2 is the last one: "Continue" becomes "Confirm".
    const effectiveStep2ButtonText = $derived(skipPasswordConfirmation && step2ButtonText === 'Continue' ? 'Confirm' : step2ButtonText);
    const initialStep = $derived(checkboxes.length ? 1 : 2);

    // The confirmation text can hold HTML entities (the Blade view escapes it); compare with the decoded text.
    const decodedConfirmationText = $derived.by(() => {
        const textarea = document.createElement('textarea');
        textarea.innerHTML = confirmationText;
        return textarea.value;
    });

    const initialSelection = (): string[] => checkboxes.filter((checkbox) => checkbox.checked).map((checkbox) => checkbox.id);

    // svelte-ignore state_referenced_locally
    let step = $state(checkboxes.length ? 1 : 2);
    let password = $state('');
    let passwordError = $state('');
    let userConfirmationText = $state('');
    let submitting = $state(false);
    // svelte-ignore state_referenced_locally
    let selectedActions = $state<string[]>(initialSelection());
    const uid = $props.id();
    const passwordId = `password-confirm-${uid}`;
    const confirmationTextId = `confirmation-text-${uid}`;

    function resetModal(): void {
        step = initialStep;
        password = '';
        submitting = false;
        userConfirmationText = '';
        selectedActions = initialSelection();
    }

    function close(): void {
        open = false;
        resetModal();
    }

    function setAction(id: string, checked: boolean): void {
        selectedActions = selectedActions.filter((selectedId) => selectedId !== id);
        if (checked) {
            selectedActions.push(id);
        }
    }

    async function submitForm(): Promise<ConfirmationResult> {
        if (needsPassword && !password) {
            passwordError = 'Password is required.';
            return passwordError;
        }
        return onsubmit?.({ password: needsPassword ? password : '', selectedActions: [...selectedActions] });
    }

    async function confirmStep2(): Promise<void> {
        if (dispatchEvent) {
            open = false;
            await tick();
            toast(dispatchEventType, dispatchEventMessage);
        }
        if (needsPassword) {
            step++;
            return;
        }
        submitting = true;
        open = false;
        await tick();
        try {
            await submitForm();
            resetModal();
        } catch {
            submitting = false;
            open = true;
        }
    }

    async function confirmStep3(): Promise<void> {
        if (dispatchEvent) {
            toast(dispatchEventType, dispatchEventMessage);
        }
        submitting = true;
        open = false;
        await tick();
        try {
            const result = await submitForm();
            submitting = false;
            if (typeof result === 'string') {
                open = true;
                passwordError = result;
                password = '';
            } else {
                resetModal();
            }
        } catch {
            submitting = false;
            open = true;
        }
    }

    function trap(node: HTMLElement): { destroy(): void } {
        return { destroy: trapFocus(node) };
    }

    function focusOnMount(node: HTMLElement): void {
        tick().then(() => node.focus());
    }

    const triggerTitle = $derived(typeof buttonTitle === 'function' ? null : buttonTitle);
</script>

<svelte:window onkeydown={(event) => { if (event.key === 'Escape' && open) close(); }} />

{#snippet titleContent()}
    {#if typeof buttonTitle === 'function'}
        {@render buttonTitle()}
    {:else}
        {triggerTitle}
    {/if}
{/snippet}

{#snippet listItem(text: string)}
    <li class="flex items-start gap-2 text-[12px] leading-5 text-red-600 dark:text-red-400">
        <span class="shrink-0" aria-hidden="true">-</span>
        <span>{text}</span>
    </li>
{/snippet}

<!-- Default to inline-flex so shells with only a programmatic trigger do not paint a full-width empty block. -->
<div class={['relative h-auto max-w-full', buttonFullWidth ? 'flex w-full' : 'inline-flex w-auto', open && 'z-40', className]}>
    {#if trigger}
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div class={['max-w-full', buttonFullWidth ? 'flex w-full min-w-0' : 'inline-flex']} onclick={() => (open = true)}>
            {@render trigger()}
        </div>
    {:else if customButton}
        <Button onclick={() => (open = true)} class={buttonFullWidth ? 'w-full' : ''}>
            {@render customButton()}
        </Button>
    {:else if content}
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div class={buttonFullWidth ? 'w-full min-w-0' : undefined} onclick={() => (open = true)}>
            {@render content()}
        </div>
    {:else if disabled}
        <Button class={buttonFullWidth ? 'w-full' : ''} isError={isErrorButton} disabled {authDisabled} tooltip={disabledTooltip}>
            {@render titleContent()}
        </Button>
    {:else if isErrorButton}
        <Button class={buttonFullWidth ? 'w-full' : ''} isError loading={loading || submitting} onclick={() => (open = true)}>
            {@render titleContent()}
        </Button>
    {:else}
        <Button class={['flex gap-2', buttonFullWidth && 'w-full'].filter(Boolean).join(' ')} isHighlighted={isHighlightedButton} loading={loading || submitting} onclick={() => (open = true)}>
            {@render titleContent()}
        </Button>
    {/if}
</div>

{#if open}
    <div use:portal class="fixed inset-0 z-99 flex min-h-full items-center justify-center overflow-y-auto p-4">
        <div class="absolute inset-0 bg-black/50 backdrop-blur-[2px]"
            in:opacity={{ duration: 200, easing: easeOut }} out:opacity={{ duration: 150, easing: easeIn }}></div>
        <div use:trap role="dialog" aria-modal="true" aria-label={title}
            in:popover={{ duration: 200, easing: easeOut }} out:popover={{ duration: 150, easing: easeIn }}
            class="application-settings-form application-settings-section relative flex max-h-[calc(100dvh-2rem)] w-full flex-col lg:min-w-[36rem] lg:max-w-2xl"
            style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">
            <header class="flex-nowrap!">
                <h3 class="min-w-0 flex-1 truncate">{title}</h3>
                <button type="button" onclick={close} aria-label="Close"
                    class="flex size-7 shrink-0 items-center justify-center rounded-md text-neutral-500 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                    <Reicon name="x" />
                </button>
            </header>
            <div class="application-settings-section-body min-h-0 flex-1 overflow-y-auto">
                <!-- x-show: the steps stay in the DOM -->
                {#if checkboxes.length}
                    <div style:display={step === 1 ? null : 'none'}>
                        {#each checkboxes as checkbox (checkbox.id)}
                            <div class="flex justify-between items-center mb-2">
                                <Checkbox fullWidth id={checkbox.id} label={checkbox.label} domValue={checkbox.id}
                                    checked={selectedActions.includes(checkbox.id)}
                                    onchange={(checked) => setAction(checkbox.id, checked)} />
                            </div>
                        {/each}
                        <div class="mt-4 flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                            <Button onclick={() => step++} class="w-auto" isError>
                                <span>{step1ButtonText}</span>
                            </Button>
                        </div>
                    </div>
                {/if}

                <div style:display={step === 2 ? null : 'none'}>
                        <Callout type="danger" title="Warning" class="mb-4">
                            {#if typeof warningMessage === 'function'}
                                {@render warningMessage()}
                            {:else}
                                {warningMessage || 'This operation is permanent and cannot be undone. Please think again before proceeding!'}
                            {/if}
                        </Callout>
                        <div class="mb-2 text-[12px] font-medium text-neutral-700 dark:text-fg-dim">The following actions will be performed:</div>
                        <ul class="mb-4 space-y-2">
                            {#each actions as action, index (index)}
                                {@render listItem(action)}
                            {/each}
                            {#each checkboxes as checkbox (checkbox.id)}
                                {#if selectedActions.includes(checkbox.id)}
                                    <!-- A checkbox can list its own `actions`. They replace its label here. -->
                                    {#each checkbox.actions ?? [checkbox.label] as checkboxAction, index (index)}
                                        {@render listItem(checkboxAction)}
                                    {/each}
                                {:else if checkbox.defaultWarning}
                                    {@render listItem(checkbox.defaultWarning)}
                                {/if}
                            {/each}
                        </ul>
                        {#if needsText}
                            <div class="mb-4">
                                <h4 class="mb-1 text-[12px] font-semibold">Confirm actions</h4>
                                <p class="mb-2 text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">{confirmationLabel}</p>
                                <div class="relative mb-2">
                                    <div class="relative">
                                        <input type="text" value={decodedConfirmationText} readonly class="input" aria-label="Text to type">
                                        <CopyButton value={decodedConfirmationText} class="absolute top-1/2 right-2 -translate-y-1/2" />
                                    </div>
                                </div>
                                <label for={confirmationTextId} class="mt-4 mb-1.5 block text-[12px] font-medium text-neutral-700 dark:text-fg-dim">
                                    {shortConfirmationLabel}
                                </label>
                                <input type="text" id={confirmationTextId} bind:value={userConfirmationText} class="input w-full">
                            </div>
                        {/if}
                        <div class="mt-4 flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                            {#if checkboxes.length}
                                <Button onclick={() => step--}>Back</Button>
                            {:else}
                                <Button onclick={close}>Cancel</Button>
                            {/if}
                            <Button showLoadingIndicator={false} class="w-auto" isError onclick={confirmStep2}
                                disabled={submitting || (needsText && userConfirmationText !== decodedConfirmationText)}>
                                {#if submitting}<LoadingOnButton />{/if}
                                <span>{effectiveStep2ButtonText}</span>
                            </Button>
                        </div>
                </div>

                {#if needsPassword}
                    <div style:display={step === 3 ? null : 'none'}>
                        <Callout type="danger" title="Final Confirmation" class="mb-4">
                            Please enter your password to confirm this destructive action.
                        </Callout>
                        <div class="flex flex-col gap-2 mb-4">
                            <label for={passwordId} class="block text-sm font-medium text-gray-700 dark:text-gray-300">
                                Your Password
                            </label>
                            <!-- Rendered only on this step: password managers do not detect a hidden field that becomes visible. -->
                            <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
                            {#if step === 3}
                            <form onsubmit={(event) => event.preventDefault()} onkeydown={(event) => event.key === 'Enter' && event.preventDefault()}>
                                <input type="text" name="username" autocomplete="username" value={userEmail} style="display: none;">
                                <input type="password" id={passwordId} bind:value={password} use:focusOnMount
                                    class="w-full input" placeholder="Enter your password" autocomplete="current-password">
                            </form>
                            {/if}
                            {#if passwordError}
                                <p class="mt-1 text-sm text-red-500">{passwordError}</p>
                            {/if}
                        </div>
                        <div class="mt-4 flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                            <Button onclick={() => step--}>Back</Button>
                            <Button showLoadingIndicator={false} disabled={!password || submitting} class="w-auto" isError onclick={confirmStep3}>
                                {#if submitting}<LoadingOnButton />{/if}
                                <span>{step3ButtonText}</span>
                            </Button>
                        </div>
                    </div>
                {/if}
            </div>
        </div>
    </div>
{/if}
