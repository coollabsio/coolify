import { router } from '@inertiajs/svelte';

/**
 * Reloads a team list page with new query parameters (the Livewire properties of a server-side list: search,
 * filters, sort, page size, page). Parameters with their default value are left out, and ?ui= of the current URL is
 * kept, so the page stays on the stack that it was opened with.
 */
export function visitWithQuery(
    params: Record<string, string | number>,
    defaults: Record<string, string | number>,
    only: string[],
    callbacks: { onStart?: () => void; onFinish?: () => void } = {},
): void {
    const current = new URL(window.location.href);
    const query: Record<string, string> = {};
    const ui = current.searchParams.get('ui');
    if (ui) {
        query.ui = ui;
    }
    for (const [key, value] of Object.entries(params)) {
        if (String(value) !== String(defaults[key] ?? '')) {
            query[key] = String(value);
        }
    }
    router.get(current.pathname, query, {
        only,
        preserveState: true,
        preserveScroll: true,
        replace: true,
        onStart: callbacks.onStart,
        onFinish: callbacks.onFinish,
    });
}
