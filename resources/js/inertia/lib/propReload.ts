import { router } from '@inertiajs/svelte';
import { onDestroy } from 'svelte';

/**
 * Runs `apply` after each server answer that carries the prop `prop`, for local state that the prop replaces (a form,
 * a polled status). Do not use an $effect on the prop for this: Inertia makes a new object of every prop on each partial
 * reload, also of the props that it did not request, so the effect puts back the values of the last full load.
 * Call it during component initialisation.
 */
export function onPropReload(prop: string, apply: () => void): void {
    // A failed request also finishes, so remember which requests changed the page.
    const answered = new Set<string | undefined>();
    const stops = [
        router.on('success', (event) => void answered.add(event.detail.visitId)),
        // Validation errors: the page has the new props too.
        router.on('error', (event) => void answered.add(event.detail.visitId)),
        router.on('finish', (event) => {
            const { id, only, prefetch } = event.detail.visit;
            if (answered.delete(id) && !prefetch && (only.length === 0 || only.includes(prop))) {
                apply();
            }
        }),
    ];
    onDestroy(() => stops.forEach((stop) => stop()));
}
