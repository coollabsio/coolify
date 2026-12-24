<script lang="ts">
    // A forms/textarea of a SavedForm: the value, the changed mark, and the error of the field `id`.
    import Textarea, { type TextareaProps } from '@/components/ui/Textarea.svelte';
    import type { SavedForm } from './savedForm.svelte';

    let { form, id, ...rest }: Omit<TextareaProps, 'id' | 'value' | 'dirty' | 'error'> & { form: SavedForm; id: string } = $props();
</script>

<Textarea {id} {...rest} dirty={form.isDirty(id)} error={form.errors[id] ?? null}
    bind:value={() => String(form.values[id] ?? ''), (value) => (form.values[id] = value ?? '')} />
