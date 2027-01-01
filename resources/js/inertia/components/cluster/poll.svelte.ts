import { router } from '@inertiajs/svelte';

/**
 * wire:poll of a cluster or Node page: while `active()` is true and the browser tab is visible, reloads the page
 * props in `only`. Call it during component initialization.
 */
export function pollProps(active: () => boolean, only: string[], seconds = 5): void {
    const isActive = $derived(active());

    $effect(() => {
        if (!isActive) {
            return;
        }
        const timer = setInterval(() => {
            if (document.visibilityState === 'visible') {
                router.reload({ only });
            }
        }, seconds * 1000);

        return () => clearInterval(timer);
    });
}
