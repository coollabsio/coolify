/**
 * The `matches(values)` of the Alpine data of the shared variables list pages: true when the search is empty or
 * one of the values contains it (case-insensitive).
 */
export function matchesSearch(search: string, values: (string | null | undefined)[]): boolean {
    const query = search.trim().toLowerCase();

    return !query || values.some((value) => String(value || '').toLowerCase().includes(query));
}

export type ListViewMode = 'grid' | 'list';

/** The remembered list / grid view of a list page (localStorage, like the Blade page). */
export function storedViewMode(storageKey: string): ListViewMode {
    const stored = typeof localStorage === 'undefined' ? null : localStorage.getItem(storageKey);

    return stored === 'list' ? 'list' : 'grid';
}
