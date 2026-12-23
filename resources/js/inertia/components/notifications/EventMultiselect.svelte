<script lang="ts" module>
    export type NotificationEvent = { key: string; property: string; label: string; enabled: boolean };
    export type NotificationEventGroup = { id: string; label: string; events: NotificationEvent[] };
</script>

<script lang="ts">
    // components/notification/event-multiselect.blade.php: a list of events of one group. Each option toggles its
    // event at once (TogglesNotificationEvents::toggleEvent()); the panel stays open.
    import { clickOutside } from '@/lib/shell.svelte';
    import { easeIn, easeOut } from '@/lib/transitions';
    import type { TransitionConfig } from 'svelte/transition';

    let { id, label, events, disabled = false, ontoggle }: {
        id: string;
        label: string;
        events: NotificationEvent[];
        disabled?: boolean;
        ontoggle: (property: string) => void;
    } = $props();

    let open = $state(false);
    const selectedLabels = $derived(events.filter((event) => event.enabled).map((event) => event.label));

    /** x-transition of the panel: opacity-0 -translate-y-1 scale-[0.98], 100 ms ease-out in, 75 ms ease-in out. */
    function panelTransition(_node: Element, { duration, easing }: { duration: number; easing: (t: number) => number }): TransitionConfig {
        return { duration, easing, css: (t) => `opacity: ${t}; transform: translateY(${(t - 1) * 0.25}rem) scale(${0.98 + 0.02 * t})` };
    }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (open = false)} />

<div class="w-full min-w-0" use:clickOutside={() => (open = false)}>
    <label for="{id}-trigger" class="mb-1.5 block text-[12px] font-medium text-black dark:text-fg">
        {label}
    </label>
    <div class="relative min-w-0">
        <button id="{id}-trigger" type="button" class="listbox-trigger" onclick={() => (open = !open)} {disabled}
            aria-haspopup="listbox" aria-expanded={open} title={selectedLabels.length > 0 ? selectedLabels.join(', ') : undefined}>
            <span class="listbox-trigger-label">
                {selectedLabels.length === 0 ? 'No events selected' : selectedLabels.join(', ')}
            </span>
            <span
                class="shrink-0 rounded-full bg-neutral-100 px-1.5 py-0.5 text-[10px] font-medium text-neutral-500 dark:bg-white/[0.07] dark:text-fg-dim">
                {selectedLabels.length}/{events.length}
            </span>
            <svg xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="2"
                stroke="currentColor" class="size-3.5 shrink-0 opacity-60">
                <path stroke-linecap="round" stroke-linejoin="round" d="m8 9 4-4 4 4m0 6-4 4-4-4" />
            </svg>
        </button>

        {#if open}
            <div class="listbox-panel" role="listbox" aria-multiselectable="true"
                in:panelTransition={{ duration: 100, easing: easeOut }} out:panelTransition={{ duration: 75, easing: easeIn }}>
                {#each events as event (event.property)}
                    <button type="button" class="listbox-option" role="option" aria-selected={event.enabled ? 'true' : 'false'}
                        onclick={() => ontoggle(event.property)} {disabled}>
                        <span class="truncate">{event.label}</span>
                        <span class={[
                            'flex size-4 shrink-0 items-center justify-center rounded-[5px] border',
                            event.enabled
                                ? 'border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white'
                                : 'border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]',
                        ]}>
                            {#if event.enabled}
                                <svg class="size-3" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                    <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor" stroke-width="1.8"
                                        stroke-linecap="round" stroke-linejoin="round" />
                                </svg>
                            {/if}
                        </span>
                    </button>
                {/each}
            </div>
        {/if}
    </div>
</div>
