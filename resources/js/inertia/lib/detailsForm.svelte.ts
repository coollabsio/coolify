import { router } from '@inertiajs/svelte';
import type { RequestPayload } from '@inertiajs/core';
import { formState } from '@/lib/formState.svelte';
import { onPropReload } from '@/lib/propReload';

/**
 * The name and description form of a project, an environment, or a team (with its switches), saved by an Inertia visit.
 * `prop` is the page prop with the saved record. `submitted` gives the submitted values after a failed save (the
 * Livewire properties keep them). Like Livewire, every request takes over the form values, also a save that fails.
 * Call it during component initialisation.
 */
export function detailsForm<T extends { name: string; description: string | null }>(
    prop: string,
    read: () => T,
    submitted: () => Partial<Record<keyof T, unknown>> | null,
) {
    const state = formState(read);
    let busy = $state(false);

    onPropReload(prop, () => {
        const values = submitted();
        state.load(values ? { ...state.form, ...fitting(values) } : read());
    });

    /** The submitted values of the type of their field. Only the description can be null. */
    function fitting(values: Partial<Record<keyof T, unknown>>): Partial<T> {
        return Object.fromEntries(Object.entries(values).filter(([field, value]) => field === 'description'
            ? value === null || typeof value === 'string'
            : field in state.form && typeof value === typeof state.form[field as keyof T])) as Partial<T>;
    }

    return {
        ...state,
        /** wire:loading.attr="disabled" of x-forms.input: the fields are disabled while a request runs. */
        get busy(): boolean { return busy; },
        send(method: 'post' | 'delete', url: string, data: RequestPayload): void {
            busy = true;
            state.markSaved();
            router.visit(url, { method, data, preserveScroll: true, preserveState: true, onFinish: () => (busy = false) });
        },
    };
}
