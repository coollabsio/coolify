import { sectionRequest } from '@/components/resource/section';

type FormValue = string | number | boolean | null | undefined;
export type FormValues = Record<string, FormValue>;

/**
 * A form of the cluster General pages that saves with one endpoint (Sections\ClusterGeneral\SavesClusterGeneral). The
 * page polls its props, so new props only change the fields that the user did not edit (follow()).
 */
export class SavedForm {
    values = $state<FormValues>({});
    errors = $state<Record<string, string>>({});
    saving = $state(false);
    /** The last server snapshot (wire:dirty). A sent form is not dirty anymore, also when it has errors. */
    private snapshot = $state<FormValues>({});
    /** The saved values of the last props or answer. */
    private server: FormValues;

    readonly dirty = $derived(Object.keys(this.values).some((field) => this.isDirty(field)));

    constructor(initial: FormValues) {
        this.server = { ...initial };
        this.values = { ...initial };
        this.snapshot = { ...initial };
    }

    isDirty(field: string): boolean {
        return this.values[field] !== this.snapshot[field];
    }

    /** New props: a field that another user or tab saved gets the new value, unless this user edited it. */
    follow(next: FormValues): void {
        for (const [field, value] of Object.entries(next)) {
            if (value === this.server[field]) {
                continue;
            }
            if (this.values[field] === this.server[field]) {
                this.values[field] = value;
            }
            this.snapshot[field] = value;
            this.server[field] = value;
        }
    }

    /** Sends the form with `extra`, and answers whether the server saved it. */
    async save(url: string, extra: Record<string, unknown> = {}): Promise<boolean> {
        if (this.saving) {
            return false;
        }
        const sent = { ...this.values };
        const before = { ...this.snapshot };
        this.snapshot = { ...sent };
        this.saving = true;
        const { errors, body } = await sectionRequest<{ saved?: boolean; values?: FormValues | null }>(url, { ...sent, ...extra }, { reload: ['sectionProps', 'layout'] });
        this.saving = false;
        this.errors = errors;
        if (!body?.saved) {
            if (Object.keys(errors).length === 0) {
                this.snapshot = before;
            }
            return false;
        }
        for (const [field, value] of Object.entries(body.values ?? {})) {
            // Keep what the user typed while the request ran.
            if (this.values[field] === sent[field]) {
                this.values[field] = value;
            }
            this.snapshot[field] = value;
            this.server[field] = value;
        }
        return true;
    }
}
