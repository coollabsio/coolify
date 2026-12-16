<script lang="ts">
    // components/forms/input.blade.php (text and password types).
    import type { HTMLInputAttributes } from 'svelte/elements';
    import CopyButton from './CopyButton.svelte';
    import FieldError from './FieldError.svelte';
    import Helper from './Helper.svelte';
    import Reicon from './Reicon.svelte';

    let {
        id,
        value = $bindable(''),
        type = 'text',
        label = null,
        helper = null,
        error,
        required = false,
        disabled = false,
        readonly = false,
        allowToPeak = true,
        copyable = type === 'password',
        autocomplete = 'off',
        placeholder = '',
    }: {
        /** The form field name. */
        id: string;
        value?: string | null;
        type?: 'text' | 'password' | 'email' | 'url';
        label?: string | null;
        /** HTML. */
        helper?: string | null;
        error?: string;
        required?: boolean;
        disabled?: boolean;
        readonly?: boolean;
        allowToPeak?: boolean;
        copyable?: boolean;
        autocomplete?: HTMLInputAttributes['autocomplete'];
        placeholder?: string;
    } = $props();

    const uid = $props.id();
    const htmlId = $derived(`${id}-${uid}`);
    const hasPeek = $derived(type === 'password' && allowToPeak);
    const inputClass = $derived(
        ['input', hasPeek && 'input-with-password-toggle', copyable && (hasPeek ? 'input-with-copy-and-peek' : 'input-with-copy-button')]
            .filter(Boolean)
            .join(' '),
    );
    let revealed = $state(false);
</script>

<div class="w-full">
    {#if label}
        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
            <label for={htmlId} class="mb-0! flex items-center gap-1 text-sm font-medium leading-4"><span id="{htmlId}-label">{label}</span>
                {#if required}
                    <span class="text-helper">*</span>
                {/if}
            </label>
            {#if helper}
                <Helper {helper} />
            {/if}
        </div>
    {/if}
    {#if type === 'password'}
        <div class="relative">
            <input {autocomplete} bind:value type={revealed ? 'text' : 'password'} class={[inputClass, revealed && !disabled && 'truncate']}
                {required} {readonly} {disabled} id={htmlId} aria-labelledby={label ? `${htmlId}-label` : undefined}
                name={id} {placeholder} aria-placeholder={placeholder} />
            {#if allowToPeak}
                <button type="button" onclick={() => (revealed = !revealed)}
                    class="password-toggle flex absolute inset-y-0 right-0 z-10 items-center pr-2 cursor-pointer text-neutral-500 hover:text-black dark:text-neutral-400 dark:hover:text-white"
                    aria-label="Toggle password visibility">
                    <Reicon name={revealed ? 'eye-off2' : 'eye'} class="size-[18px]" />
                </button>
            {/if}
            {#if copyable}
                <CopyButton value={() => value ?? ''} class="absolute top-1/2 z-10 -translate-y-1/2 {allowToPeak ? 'right-8' : 'right-1'}" />
            {/if}
        </div>
    {:else}
        <input {autocomplete} bind:value class={inputClass} {required} {readonly} {type} {disabled} id={htmlId}
            aria-labelledby={label ? `${htmlId}-label` : undefined} name={id} {placeholder} />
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
