<script lang="ts">
    // components/copy-button.blade.php with resources/js/copy-button.js.
    import Reicon from './Reicon.svelte';
    import { toast } from '@/lib/toast';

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
            if (navigator.clipboard?.writeText && window.isSecureContext) {
                await navigator.clipboard.writeText(text);
            } else {
                // Deprecated, but the only copy path on plain http (non-secure contexts).
                const previousFocus = document.activeElement as HTMLElement | null;
                const textarea = document.createElement('textarea');
                textarea.value = text;
                textarea.setAttribute('readonly', '');
                textarea.setAttribute('tabindex', '-1');
                textarea.style.position = 'fixed';
                textarea.style.left = '-9999px';
                button?.after(textarea);
                textarea.focus({ preventScroll: true });
                textarea.select();
                const ok = document.execCommand('copy');
                textarea.remove();
                previousFocus?.focus?.({ preventScroll: true });
                if (!ok) {
                    throw new Error('Copy command was rejected.');
                }
            }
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
