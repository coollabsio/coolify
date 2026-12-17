import { keepSvelteUi } from '@/lib/shell.svelte';
import { router } from '@inertiajs/svelte';
import { toast } from '@/lib/toast';
import { postJson } from './search';

/** Opens a URL as the shell does: a Svelte page with an Inertia visit, any other page in full. */
export function openUrl(url: string): void {
    if (window.__coolifyInertiaVisit) {
        window.__coolifyInertiaVisit(url);
    } else {
        window.location.href = keepSvelteUi(url);
    }
}

/**
 * Sends a create dialog of the palette (wire:submit). Opens the page of the new record; a refused form shows
 * the error toast of handleError(), as the Livewire form does.
 */
export async function submitCreate(path: string, body: Record<string, unknown>): Promise<void> {
    try {
        const result = await postJson(path, body);
        if (result.redirect) {
            openUrl(result.redirect);
        } else if (result.message) {
            toast('error', 'Error', result.message);
        }
    } catch (error) {
        toast('error', 'Error', error instanceof Error ? error.message : String(error));
    }
}

/**
 * Calls `callback` when an Inertia visit opens another page (wire:navigate renders the whole page again), not for a
 * reload of the open page. Returns the cleanup.
 */
export function onPageChange(callback: () => void): () => void {
    let path = window.location.pathname;
    return router.on('navigate', (event) => {
        const next = new URL(event.detail.page.url, window.location.href).pathname;
        if (next !== path) {
            path = next;
            callback();
        }
    });
}
