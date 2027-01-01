<script lang="ts">
    // A forms/input of a SavedForm: the value, the changed mark, and the error of the field `id`.
    import Input, { type InputProps } from '@/components/ui/Input.svelte';
    import type { SavedForm } from './savedForm.svelte';

    let { form, id, ...rest }: Omit<InputProps, 'id' | 'value' | 'dirty' | 'error'> & { form: SavedForm; id: string } = $props();
</script>

<Input {id} {...rest} dirty={form.isDirty(id)} error={form.errors[id] ?? null}
    bind:value={() => form.values[id] as string | number | null, (value) => (form.values[id] = value)} />
