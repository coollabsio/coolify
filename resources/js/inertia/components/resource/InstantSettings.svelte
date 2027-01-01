<script lang="ts" module>
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';

    export type InstantSetting = {
        field: string;
        label: string;
        helper: string;
        /** The options in display order, with the value of each one. */
        options: [value: boolean, label: string][];
        /** Locks the listbox because of the other values of the form. */
        disabled?: (form: Record<string, boolean>) => boolean;
    };
</script>

<script lang="ts">
    // A grid of on/off listboxes that save together as soon as the user selects a value (x-forms.listbox with onChange).
    // After a failed save they show the saved values again.
    import Listbox from '@/components/ui/Listbox.svelte';
    import { configurationChangedReload, sectionRequest } from './section';

    let { settings, form, url, disabled }: {
        settings: InstantSetting[];
        form: Record<string, boolean>;
        url: string;
        disabled: boolean;
    } = $props();

    // svelte-ignore state_referenced_locally
    let values = $state<Record<string, boolean>>({ ...form });
    const reset = (): void => {
        values = { ...form };
    };
    $effect.pre(reset);

    async function save(): Promise<void> {
        const result = await sectionRequest<{ failed?: boolean }>(url, { ...values }, { reload: configurationChangedReload });
        if (!result.ok || result.body?.failed) {
            reset();
        }
    }

    const listboxOptions = (options: InstantSetting['options']): ListboxOption[] => options.map(([value, label]) => ({ value: String(value), label }));
</script>

<div class="grid w-full gap-4 sm:grid-cols-2">
    {#each settings as setting (setting.field)}
        <Listbox id={setting.field} label={setting.label} helper={setting.helper} options={listboxOptions(setting.options)}
            disabled={disabled || (setting.disabled?.(form) ?? false)}
            bind:value={() => String(values[setting.field]), (value) => (values[setting.field] = value === 'true')} onchange={save} />
    {/each}
</div>
