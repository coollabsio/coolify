<script lang="ts">
    // components/forms/input.blade.php as the auth views use it: a native form field (no Livewire binding),
    // with autofocus and without the copy button (:copyable="false").
    import { show } from '@/components/auth/show';
    import type { HTMLInputAttributes } from 'svelte/elements';
    import FieldError from '@/components/ui/FieldError.svelte';
    import { iconHref } from '@/lib/shell.svelte';

    let {
        name,
        id = null,
        type = 'text',
        value = '',
        label = null,
        required = false,
        disabled = false,
        autofocus = false,
        autocomplete = 'off',
        error = null,
        input = $bindable(),
    }: {
        name: string;
        /** Blade `id`: the field gets the id "{id}-{suffix}" and shows its first validation message (@error). */
        id?: string | null;
        type?: 'text' | 'email' | 'password';
        value?: string;
        label?: string | null;
        required?: boolean;
        disabled?: boolean;
        autofocus?: boolean;
        autocomplete?: HTMLInputAttributes['autocomplete'];
        error?: string | null;
        /** The <input> element (Blade x-ref). */
        input?: HTMLInputElement;
    } = $props();

    const uid = $props.id();
    const htmlId = $derived(id ? `${id}-${uid}` : `${name}-${uid}`);
    let revealed = $state(false);
    // Blade writes empty minlength="" and maxlength="" attributes.
    const emptyLengthAttributes: Record<string, string> = { minlength: '', maxlength: '' };
</script>

<div class="w-full">
    {#if label}
        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
            <label for={htmlId} class="mb-0! flex items-center gap-1 text-sm font-medium leading-4"><span id="{htmlId}-label">{label}</span>
                {#if required}
                    <span class="text-helper">*</span>
                {/if}
            </label>
        </div>
    {/if}
    {#if type === 'password'}
        <div class="relative">
            <!-- svelte-ignore a11y_autofocus -->
            <input bind:this={input} {autocomplete} {value} type={revealed ? 'text' : 'password'}
                class={['input input-with-password-toggle', revealed && !disabled && 'truncate']} {required} {disabled}
                id={htmlId} aria-labelledby={label ? `${htmlId}-label` : undefined} {name} placeholder="" aria-placeholder=""
                {autofocus}>
            <button type="button" onclick={() => (revealed = !revealed)}
                class="password-toggle flex absolute inset-y-0 right-0 z-10 items-center pr-2 cursor-pointer text-neutral-500 hover:text-black dark:text-neutral-400 dark:hover:text-white"
                aria-label="Toggle password visibility">
                <!-- Blade renders both icons and hides one (x-show). -->
                {#each [['eye', !revealed], ['eye-off2', revealed]] as const as [icon, shown] (icon)}
                    <svg class="size-4 size-[18px]" {@attach show(shown)} viewBox="0 0 24 24" fill="none"
                        xmlns="http://www.w3.org/2000/svg" aria-hidden="true">
                        <use href={iconHref(icon)}></use>
                    </svg>
                {/each}
            </button>
        </div>
    {:else}
        <!-- svelte-ignore a11y_autofocus -->
        <input bind:this={input} {autocomplete} value={value || undefined} class="input" {required} {type} {disabled}
            min="" max="" {...emptyLengthAttributes} id={htmlId} aria-labelledby={label ? `${htmlId}-label` : undefined}
            {name} placeholder="" {autofocus}>
    {/if}
    {#if error}
        <label class="label">
            <span class="text-red-500 label-text-alt"><FieldError message={error} /></span>
        </label>
    {/if}
</div>
