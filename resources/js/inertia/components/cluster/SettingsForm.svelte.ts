import { router } from '@inertiajs/svelte';
import { untrack } from 'svelte';
import { sectionRequest } from '@/components/resource/section';

/** App\Support\ClusterPageData::formValues(): the properties of the forms of Livewire\NodeCluster\Show. */
export type ClusterFormValues = {
    name: string;
    description: string | null;
    cidr: string;
    wireguardInterface: string;
    wireguardPort: number | string;
    cpuPressureThreshold: number | string;
    memoryPressureThreshold: number | string;
    diskPressureThreshold: number | string;
    resourceStaleAfterMinutes: number | string;
    failoverDelaySeconds: number | string;
    isFailoverPaused: boolean;
    imageStorage: string;
    imageRepository: string | null;
    imageRegistryCredentialUuid: string | null;
};

export type ClusterFormField = keyof ClusterFormValues;

/** saveSettings() saves these fields together, on the General and the Advanced page. */
export const settingsFields: ClusterFormField[] = ['name', 'description', 'cidr', 'wireguardInterface', 'wireguardPort'];

/**
 * The settings forms of a cluster page. They share one state, like the properties of the Livewire component: each save
 * sends the fields of one form, a successful save fills every field with the saved values, and any save makes the
 * current values the clean ones (wire:dirty compares with the last values that the server got). Nothing else fills the
 * fields, so a poll of the page keeps the edits.
 */
export class SettingsForm {
    values = $state() as ClusterFormValues;
    errors = $state<Partial<Record<ClusterFormField, string>>>({});
    saving = $state(false);
    #clean = $state() as ClusterFormValues;
    #savedForm: () => ClusterFormValues;
    #actionUrl: () => string;

    /** `savedForm` reads the `form` prop of the page. */
    constructor(savedForm: () => ClusterFormValues, actionUrl: () => string) {
        this.#savedForm = savedForm;
        this.#actionUrl = actionUrl;
        this.#fill(untrack(savedForm));
    }

    #fill(form: ClusterFormValues): void {
        this.values = { ...form };
        this.#clean = { ...form };
    }

    isDirty(...fields: ClusterFormField[]): boolean {
        return fields.some((field) => String(this.values[field] ?? '') !== String(this.#clean[field] ?? ''));
    }

    /** Sends `fields` to the action endpoint `action`. The errors show under the fields. */
    async save(action: string, fields: ClusterFormField[]): Promise<void> {
        if (this.saving) {
            return;
        }
        this.saving = true;
        const sent = $state.snapshot(this.values);
        const data = Object.fromEntries(fields.map((field) => [field, sent[field]]));
        const { ok, errors } = await sectionRequest(`${this.#actionUrl()}/${action}`, data, { reload: [] });
        this.#clean = sent;
        this.errors = errors;
        this.saving = false;
        if (ok) {
            router.reload({ only: ['form', 'data', 'clusterLayout'], onSuccess: () => this.#fill(this.#savedForm()) });
        }
    }
}
