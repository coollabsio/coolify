<script lang="ts">
    // components/table/dropdown.blade.php: a trigger and a fixed panel below it (above it when there is no room).
    // Like x-show, the panel stays in the DOM while it is closed.
    import type { Snippet } from 'svelte';
    import { tick } from 'svelte';
    import { cssEasing } from './easing';

    let {
        panelClass = '',
        role = 'listbox',
        multiselectable = false,
        trigger,
        children,
    }: {
        panelClass?: string;
        role?: string;
        multiselectable?: boolean;
        trigger: Snippet<[boolean]>;
        children: Snippet<[() => void]>;
    } = $props();

    let open = $state(false);
    let shown = $state(false);
    let panelStyle = $state('position: fixed; min-width: 0; visibility: hidden;');
    let root = $state<HTMLDivElement>();
    let triggerElement = $state<HTMLDivElement>();
    let panel = $state<HTMLDivElement>();

    // x-transition: enter "transition ease-out duration-150", leave "transition ease-in duration-100",
    // opacity-0 -translate-y-1 scale-[0.98] <-> opacity-100 translate-y-0 scale-100.
    const closedFrame = { opacity: 0, transform: 'translateY(-0.25rem) scale(0.98)' };
    const openFrame = { opacity: 1, transform: 'translateY(0) scale(1)' };

    async function toggle(): Promise<void> {
        if (open) {
            close();
            return;
        }
        panelStyle = 'position: fixed; min-width: 0; visibility: hidden;';
        open = true;
        shown = true;
        await tick();
        panel?.getAnimations().forEach((animation) => animation.cancel());
        panel?.animate([closedFrame, openFrame], { duration: 150, easing: cssEasing('--ease-out', 'cubic-bezier(0.23, 1, 0.32, 1)') });
        // Alpine starts the CSS transition in the next frame and measures in the frame after it, one frame into the
        // scale animation. Measuring at the same moment places the panel at the same (scaled) position.
        requestAnimationFrame(() => requestAnimationFrame(() => updatePosition()));
    }

    export function close(): void {
        if (!open) {
            return;
        }
        open = false;
        const animation = panel?.animate([openFrame, closedFrame], { duration: 100, easing: cssEasing('--ease-in', 'cubic-bezier(0.4, 0, 1, 1)'), fill: 'forwards' });
        if (!animation) {
            shown = false;
            return;
        }
        animation.finished.then(() => {
            if (!open) {
                shown = false;
            }
            animation.cancel();
        }).catch(() => {});
    }

    function updatePosition(retried = false): void {
        if (!open || !triggerElement || !panel) {
            return;
        }
        const triggerRect = triggerElement.getBoundingClientRect();
        const panelRect = panel.getBoundingClientRect();
        if (panelRect.width === 0 && !retried) {
            requestAnimationFrame(() => updatePosition(true));
            return;
        }
        const viewportPadding = 8;
        const left = Math.max(viewportPadding, Math.min(triggerRect.right - panelRect.width, window.innerWidth - panelRect.width - viewportPadding));
        const spaceBelow = window.innerHeight - triggerRect.bottom - viewportPadding;
        const top = spaceBelow >= panelRect.height ? triggerRect.bottom + 4 : Math.max(viewportPadding, triggerRect.top - panelRect.height - 4);

        panelStyle = `position: fixed; left: ${left}px; top: ${top}px; min-width: 0;`;
    }

    function onWindowClick(event: MouseEvent): void {
        if (open && root && !root.contains(event.target as Node)) {
            close();
        }
    }
</script>

<svelte:window onclick={onWindowClick} onkeydown={(event) => event.key === 'Escape' && close()}
    onresize={() => open && updatePosition()} onscroll={() => open && updatePosition()} />

<div class="relative" bind:this={root}>
    <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
    <div bind:this={triggerElement} onclick={toggle}>
        {@render trigger(open)}
    </div>

    <div bind:this={panel} style="{panelStyle}{shown ? '' : ' display: none;'}"
        class="listbox-panel origin-top fixed! right-auto! bottom-auto! z-[90]! mt-0! {panelClass}" {role}
        aria-multiselectable={multiselectable ? 'true' : undefined}>
        {@render children(close)}
    </div>
</div>
