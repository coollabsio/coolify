<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import type { HTMLInputAttributes } from 'svelte/elements';

    export type InputProps = {
        /** Blade `id`: the form field (wire:model) name. The element id is "{id}-{suffix}". */
        id?: string | null;
        /** The name attribute; defaults to `id`. */
        name?: string | null;
        value?: string | number | null;
        type?: 'text' | 'password' | 'email' | 'url' | 'number' | 'tel' | 'search' | 'date' | 'time' | 'datetime-local';
        label?: string | null;
        /** Text after the label, inside the <label> (Blade $labelSuffix slot). */
        labelSuffix?: Snippet;
        /** HTML. */
        helper?: string | Snippet | null;
        /** The validation message (@error). */
        error?: string | null;
        /** The value differs from the saved value (wire:dirty.class). */
        dirty?: boolean;
        required?: boolean;
        disabled?: boolean;
        readonly?: boolean;
        /** Password fields: the eye button that shows the value. */
        allowToPeak?: boolean;
        /** The copy button; defaults to true for passwords. */
        copyable?: boolean;
        /** flex-1 instead of w-full (Blade isMultiline). */
        isMultiline?: boolean;
        autocomplete?: HTMLInputAttributes['autocomplete'];
        autofocus?: boolean;
        placeholder?: string | null;
        min?: number | string | null;
        max?: number | string | null;
        step?: number | string | null;
        minlength?: number | null;
        maxlength?: number | null;
        /** A placeholder box with a spinner instead of the field. */
        loading?: boolean;
        loadingText?: string;
        /** Extra classes on the <input>. */
        class?: string;
        /** The <input> element (Blade x-ref). */
        input?: HTMLInputElement;
        oninput?: HTMLInputAttributes['oninput'];
        /** wire:model.live / blur: runs after the value changed. */
        onchange?: HTMLInputAttributes['onchange'];
        onblur?: HTMLInputAttributes['onblur'];
        onkeydown?: HTMLInputAttributes['onkeydown'];
        /** Passed through like Blade attribute merging (inputmode, pattern, aria-label). */
        inputmode?: HTMLInputAttributes['inputmode'];
        pattern?: string | null;
        ariaLabel?: string | null;
    };
</script>

<script lang="ts">
    // components/forms/input.blade.php (App\View\Components\Forms\Input).
    import { nextStepValue } from '../../../number-stepper.js';
    import { onSuccessToast } from '@/lib/toast';
    import CopyButton from './CopyButton.svelte';
    import FieldError from './FieldError.svelte';
    import Helper from './Helper.svelte';
    import Loading from './Loading.svelte';
    import Reicon from './Reicon.svelte';

    let {
        id = null,
        name = null,
        value = $bindable(''),
        type = 'text',
        label = null,
        labelSuffix,
        helper = null,
        error = null,
        dirty = false,
        required = false,
        disabled = false,
        readonly = false,
        allowToPeak = true,
        copyable,
        isMultiline = false,
        autocomplete = 'off',
        autofocus = false,
        placeholder = '',
        min = null,
        max = null,
        step = null,
        minlength = null,
        maxlength = null,
        loading = false,
        loadingText = 'Loading...',
        class: className = '',
        input = $bindable(),
        oninput,
        onchange,
        onblur,
        onkeydown,
        inputmode,
        pattern = null,
        ariaLabel = null,
    }: InputProps = $props();

    const uid = $props.id();
    const htmlId = $derived(`${id ?? name ?? 'input'}-${uid}`);
    const fieldName = $derived(name ?? id ?? htmlId);
    const isCopyable = $derived(copyable ?? type === 'password');
    const hasPeek = $derived(type === 'password' && allowToPeak);
    const dirtyClass = '[box-shadow:inset_4px_0_0_#6b16ed,inset_0_0_0_2px_#e5e5e5] dark:[box-shadow:inset_4px_0_0_#fcd452,inset_0_0_0_2px_#242424]';
    const inputClass = $derived([
        'input',
        hasPeek && 'input-with-password-toggle',
        type === 'number' && 'input-with-stepper',
        isCopyable && (hasPeek ? 'input-with-copy-and-peek' : 'input-with-copy-button'),
        className,
        dirty && dirtyClass,
    ]);
    let revealed = $state(false);
    // @success.window="type = 'password'": a saved secret is masked again.
    $effect(() => onSuccessToast(() => (revealed = false)));
    // Blade writes minlength="" and maxlength="" also without a limit.
    const lengthAttributes = $derived<Record<string, string>>({ minlength: String(minlength ?? ''), maxlength: String(maxlength ?? '') });

    function stepBy(direction: 1 | -1): void {
        if (!input || input.disabled || input.readOnly) {
            return;
        }
        input.value = nextStepValue(input, direction);
        input.dispatchEvent(new Event('input', { bubbles: true }));
        input.dispatchEvent(new Event('change', { bubbles: true }));
    }
</script>

<div class={isMultiline ? 'flex-1' : 'w-full'}>
    {#if label}
        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
            <label for={loading ? undefined : htmlId} class="mb-0! flex items-center gap-1 text-sm font-medium leading-4"><span id="{htmlId}-label">{label}</span>
                {#if required}
                    <span class="text-helper">*</span>
                {/if}
                {@render labelSuffix?.()}
            </label>
            {#if helper}
                <Helper {helper} />
            {/if}
        </div>
    {/if}
    {#if loading}
        <div class="input flex w-full items-center text-neutral-500 dark:text-fg-dim" aria-busy="true">
            <Loading text={loadingText} />
        </div>
    {:else if type === 'password'}
        <div class="relative">
            <!-- svelte-ignore a11y_autofocus -->
            <input bind:this={input} autocomplete={autocomplete ?? undefined} bind:value type={revealed ? 'text' : 'password'}
                class={[inputClass, revealed && !disabled && 'truncate']} {required} {readonly} {disabled} id={htmlId}
                aria-labelledby={label ? `${htmlId}-label` : undefined} name={fieldName} placeholder={placeholder ?? ''}
                aria-placeholder={placeholder ?? ''} {autofocus} {oninput} {onchange} {onblur} {onkeydown} {inputmode} pattern={pattern ?? undefined} aria-label={ariaLabel ?? undefined} />
            {#if allowToPeak}
                <button type="button" onclick={() => (revealed = !revealed)}
                    class="password-toggle flex absolute inset-y-0 right-0 z-10 items-center pr-2 cursor-pointer text-neutral-500 hover:text-black dark:text-neutral-400 dark:hover:text-white"
                    aria-label="Toggle password visibility">
                    <Reicon name={revealed ? 'eye-off2' : 'eye'} class="size-[18px]" />
                </button>
            {/if}
            {#if isCopyable}
                <CopyButton value={() => input?.value ?? String(value ?? '')} label="Copy to clipboard"
                    class="absolute top-1/2 z-10 -translate-y-1/2 {allowToPeak ? 'right-8' : 'right-1'}" />
            {/if}
        </div>
    {:else}
        {#snippet field()}
            <!-- svelte-ignore a11y_autofocus -->
            <input bind:this={input} autocomplete={autocomplete ?? undefined} bind:value class={inputClass} {required} {readonly}
                {type} {disabled} min={min ?? ''} max={max ?? ''} step={step ?? undefined} {...lengthAttributes} id={htmlId} aria-labelledby={label ? `${htmlId}-label` : undefined} name={fieldName}
                placeholder={placeholder ?? ''} {autofocus} {oninput} {onchange} {onblur} {onkeydown} {inputmode} pattern={pattern ?? undefined} aria-label={ariaLabel ?? undefined} />
        {/snippet}
        {#if type === 'number'}
            <div class="relative">
                {@render field()}
                <div class="number-stepper">
                    <button type="button" tabindex="-1" aria-label="Decrease" onclick={() => stepBy(-1)} disabled={disabled || readonly}>
                        <Reicon name="minus" class="size-3.5" />
                    </button>
                    <button type="button" tabindex="-1" aria-label="Increase" onclick={() => stepBy(1)} disabled={disabled || readonly}>
                        <Reicon name="plus" class="size-3.5" />
                    </button>
                </div>
            </div>
        {:else if isCopyable}
            <div class="relative">
                {@render field()}
                <CopyButton value={() => (value === null || value === undefined ? null : String(value))} label="Copy to clipboard"
                    class="absolute top-1/2 right-1 z-10 -translate-y-1/2" />
            </div>
        {:else}
            {@render field()}
        {/if}
    {/if}
    {#if !label && helper}
        <Helper {helper} />
    {/if}
    {#if error}
        <label class="label">
            <span class="text-red-500 label-text-alt"><FieldError message={error} /></span>
        </label>
    {/if}
</div>
