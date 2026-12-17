<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import type { ListboxOption } from './Listbox.svelte';

    export type InheritedListboxProps = {
        id: string;
        /** The own value of this level; '' (or null) inherits the value of the level above. */
        value?: string | number | null;
        options: ListboxOption[];
        label?: string | null;
        /** HTML. */
        helper?: string | Snippet | null;
        /** "Use {level} default ({value})"; null at the top level, which has no inherit option. */
        inheritLabel?: string | null;
        error?: string;
        disabled?: boolean;
        portal?: boolean;
        /** Called after a selection, with '' for the inherit option (the Blade onChange, $commit by default). */
        onchange?(value: string | number): void | Promise<unknown>;
    };
</script>

<script lang="ts">
    // components/forms/inherited-listbox.blade.php: a listbox whose first option inherits the value of the
    // level above. The inherit option has the value '' (stored as null).
    import Listbox from './Listbox.svelte';

    let {
        id,
        value = $bindable(''),
        options,
        label = null,
        helper = null,
        inheritLabel = null,
        error,
        disabled = false,
        portal = false,
        onchange,
    }: InheritedListboxProps = $props();

    const allOptions = $derived(inheritLabel === null ? options : [{ value: '', label: inheritLabel }, ...options]);
</script>

<Listbox {id} {label} {helper} {error} {disabled} {portal} options={allOptions} bind:value={() => value ?? '', (next) => (value = next as string | number)}
    onchange={(next) => onchange?.(next as string | number)} />
