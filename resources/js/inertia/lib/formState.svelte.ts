/**
 * The fields of a settings form, and `snapshot`: the values that the server last saw (the Livewire snapshot that
 * wire:dirty compares with). `read` gives the fields from the props.
 * After a reload, call `load` only from onPropReload(), so an answer without the prop keeps the unsaved input.
 */
export function formState<T extends object>(read: () => T) {
    const form = $state({ ...read() });
    const snapshot = $state({ ...read() });
    const isDirty = (field: keyof T): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');

    return {
        form,
        snapshot,
        isDirty,
        isFormDirty: (fields: readonly (keyof T)[] = Object.keys(form) as (keyof T)[]): boolean => fields.some((field) => isDirty(field)),
        /** Shows `values` as the saved form. */
        load(values: Partial<T> = read()): void {
            Object.assign(form, values);
            Object.assign(snapshot, values);
        },
        /** Takes over the form as saved. */
        markSaved(values: Partial<T> = form): void {
            Object.assign(snapshot, values);
        },
    };
}
