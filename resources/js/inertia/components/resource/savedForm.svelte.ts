import { untrack } from 'svelte';

type FieldValue = string | number | boolean | null | string[];

/** The text of a value for the comparison: the order of a list does not matter, and an empty field equals null. */
function normalized(value: FieldValue): string {
    return Array.isArray(value) ? JSON.stringify([...value].sort()) : String(value ?? '');
}

/**
 * A form over the saved values in the props of a section. When new props arrive (a poll or a reload), the fields
 * without unsaved input take the new values, and the others keep their input. Call it while the component initializes.
 */
export function savedForm<T extends Record<string, FieldValue>>(source: () => T) {
    let values = $state<T>({ ...source() });
    let saved = $state.raw<T>({ ...source() });

    const isDirty = (field: keyof T): boolean => normalized(values[field]) !== normalized(saved[field]);

    $effect.pre(() => {
        const next = source();
        untrack(() => {
            for (const field of Object.keys(next) as (keyof T)[]) {
                if (!isDirty(field)) {
                    values[field] = next[field];
                }
            }
            saved = { ...next };
        });
    });

    return {
        get values(): T {
            return values;
        },
        get saved(): T {
            return saved;
        },
        get dirty(): boolean {
            return (Object.keys(saved) as (keyof T)[]).some(isDirty);
        },
        isDirty,
        /** The server saved these values: the fields are clean, and take the stored form of them with the next props. */
        commit(sent: T): void {
            saved = { ...sent };
        },
        reset(): void {
            values = { ...saved };
        },
    };
}
