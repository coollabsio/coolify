import { router } from '@inertiajs/svelte';
import { untrack } from 'svelte';
import { nodeAction } from './action';

/**
 * One settings form of the General page of a Node. Any save makes the sent values the clean ones (wire:dirty compares
 * with the last values that the server got), and a successful save fills the fields with the saved values. Nothing else
 * fills the fields, so another action of the page keeps the edits.
 */
export class NodeForm<T extends Record<string, unknown>> {
    values = $state() as T;
    /** The messages of a refused save, by field name of the server. */
    errors = $state<Record<string, string>>({});
    saving = $state(false);
    #clean = $state() as T;
    #saved: () => T;

    /** `saved` reads the values of this form from the props of the page. */
    constructor(saved: () => T) {
        this.#saved = saved;
        this.#fill(untrack(saved));
    }

    #fill(values: T): void {
        this.values = { ...values };
        this.#clean = { ...values };
    }

    isDirty(field?: keyof T): boolean {
        const fields = field === undefined ? Object.keys(this.values) : [field];

        return fields.some((name) => String(this.values[name] ?? '') !== String(this.#clean[name] ?? ''));
    }

    /** Sends `payload(values)` to `url`, then reloads the props in `reload` (with the prop that `saved` reads). */
    async save(url: string, payload: (values: T) => Record<string, unknown>, reload: string[]): Promise<void> {
        if (this.saving) {
            return;
        }
        this.saving = true;
        const sent = $state.snapshot(this.values) as T;
        const { succeeded, errors } = await nodeAction(url, payload(sent));
        this.#clean = sent;
        this.errors = errors;
        this.saving = false;
        if (succeeded) {
            router.reload({ only: reload, onSuccess: () => this.#fill(this.#saved()) });
        }
    }
}
