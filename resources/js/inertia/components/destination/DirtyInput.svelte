<script lang="ts">
    // components/forms/input.blade.php (text type) with wire:model: the input shows the wire:dirty.class
    // inset bar while its value differs from the value that the server last received (`synced`).
    import FieldError from '@/components/ui/FieldError.svelte';

    let {
        id,
        value = $bindable(''),
        synced,
        label,
        error,
        required = false,
        disabled = false,
    }: {
        /** The form field name. */
        id: string;
        value?: string;
        synced: string;
        label: string;
        error?: string;
        required?: boolean;
        disabled?: boolean;
    } = $props();

    const uid = $props.id();
    const htmlId = $derived(`${id}-${uid}`);
    const dirtyClass = '[box-shadow:inset_4px_0_0_#6b16ed,inset_0_0_0_2px_#e5e5e5] dark:[box-shadow:inset_4px_0_0_#fcd452,inset_0_0_0_2px_#242424]';
</script>

<div class="w-full">
    <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
        <label for={htmlId} class="mb-0! flex items-center gap-1 text-sm font-medium leading-4"><span id="{htmlId}-label">{label}</span>
            {#if required}
                <span class="text-helper">*</span>
            {/if}
        </label>
    </div>
    <input autocomplete="off" class={['input', value !== synced && dirtyClass]} {required} bind:value {disabled} type="text"
        id={htmlId} aria-labelledby="{htmlId}-label" name={id} placeholder="" />
    {#if error}
        <label class="label">
            <span class="text-red-500 label-text-alt"><FieldError message={error} /></span>
        </label>
    {/if}
</div>
