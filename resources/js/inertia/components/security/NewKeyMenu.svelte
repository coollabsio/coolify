<script lang="ts" module>
    export type GeneratedKeyType = 'ed25519' | 'rsa' | 'mldsa44-ed25519';
</script>

<script lang="ts">
    // The menu of a "New private key" button: generate a key, or open the dialog that adds one.
    import type { Snippet } from 'svelte';
    import type { ClassValue } from 'svelte/elements';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { cubicBezier } from '@/lib/transitions';

    let { trigger, ongenerate, onmanual, class: className = '' }: {
        /** The button, with the state of the menu and the function that opens and closes it. */
        trigger: Snippet<[boolean, () => void]>;
        ongenerate: (type: GeneratedKeyType) => void;
        onmanual: () => void;
        class?: ClassValue;
    } = $props();

    let open = $state(false);

    const generated: { type: GeneratedKeyType; label: string; note?: string }[] = [
        { type: 'ed25519', label: 'Generate ED25519' },
        { type: 'rsa', label: 'Generate RSA' },
        { type: 'mldsa44-ed25519', label: 'Generate ML-DSA', note: 'post quantum' },
    ];

    // x-transition.origin.top.right: scale 95% and fade, 150 ms in, 75 ms out.
    const easing = cubicBezier(0.4, 0, 0.2, 1);
    function menuTransition(_node: Element, { duration }: { duration: number }) {
        return { duration, easing, css: (t: number) => `opacity: ${t}; transform: scale(${0.95 + 0.05 * t}); transform-origin: top right;` };
    }
</script>

<div class={['relative', className]} use:clickOutside={() => (open = false)}>
    {@render trigger(open, () => (open = !open))}
    {#if open}
        <div role="menu" in:menuTransition={{ duration: 150 }} out:menuTransition={{ duration: 75 }}
            class="listbox-panel left-auto! right-0! z-[90]! w-64! min-w-64!">
            {#each generated as { type, label, note } (type)}
                <button type="button" class="listbox-option justify-start! gap-2.5!" onclick={() => { open = false; ongenerate(type); }} role="menuitem">
                    <Reicon name="keys" class="size-3.5 shrink-0 opacity-70" />
                    {label}
                    {#if note}
                        <span class="ml-auto text-xs text-neutral-500 dark:text-fg-dim">{note}</span>
                    {/if}
                </button>
            {/each}
            <button type="button" class="listbox-option justify-start! gap-2.5!" onclick={() => { open = false; onmanual(); }} role="menuitem">
                <Reicon name="plus" class="size-3.5 shrink-0 opacity-70" />
                Add manually
            </button>
        </div>
    {/if}
</div>
