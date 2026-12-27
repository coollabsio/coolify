<script lang="ts">
    // components/copy-button.blade.php with resources/js/copy-button.js.
    import Reicon from './Reicon.svelte';
    import { toast } from '@/lib/toast';
    import { copyText } from '../../../clipboard.js';

    let {
        value,
        label = 'Copy to clipboard',
        class: className = '',
    }: {
        /** The text, or a function that returns it (or a promise of it) at the time of the click. */
        value: string | null | (() => string | null | Promise<string | null>);
        label?: string;
        class?: string;
    } = $props();

    let copied = $state(false);
    let button = $state<HTMLButtonElement>();

    async function copy(): Promise<void> {
        const text = typeof value === 'function' ? await value() : value;
        if (text === null || text === undefined) {
            toast('warning', 'Value is not available.');
            return;
        }
        try {
            await copyText(text, button);
            copied = true;
            setTimeout(() => (copied = false), 1200);
        } catch {
            toast('warning', 'Could not copy to clipboard.');
        }
    }
</script>

<button bind:this={button} type="button" title={label} aria-label={label} class={['icon-button group shrink-0', className]}
    disabled={typeof value !== 'function' && !value} onclick={copy}>
    <span class="inline-flex transition-transform duration-150 ease-out group-active:scale-75">
        {#if copied}
            <Reicon name="check" class="size-3.5 text-success" />
        {:else}
            <Reicon name="copy" class="size-3.5" />
        {/if}
    </span>
</button>
