<script lang="ts" module>
    export type CopyInputProps = {
        /** The read-only text to show and copy. */
        text: string | null;
        label?: string | null;
    };
</script>

<script lang="ts">
    // components/forms/copy-input.blade.php: a read-only field with a copy button.
    import CopyButton from './CopyButton.svelte';

    let { text, label = null }: CopyInputProps = $props();

    const uid = $props.id();
    const inputId = `copy-input-${uid}`;
    const prevent = (event: Event): void => event.preventDefault();
</script>

<div class="w-full">
    {#if label}
        <label for={inputId} class="flex gap-1 items-center mb-1 text-sm font-medium text-black dark:text-white">{label}</label>
    {/if}
    <div class="relative">
        <input id={inputId} type="text" value={text ?? ''}
            class="input input-with-copy-button bg-white dark:bg-coolgray-100 dark:read-only:bg-coolgray-100 dark:read-only:text-white"
            readonly onkeydown={prevent} onpaste={prevent} oncut={prevent} ondrop={prevent}
            onfocus={(event) => event.currentTarget.select()}>
        <CopyButton value={text} class="absolute top-1/2 right-2 -translate-y-1/2" />
    </div>
</div>
