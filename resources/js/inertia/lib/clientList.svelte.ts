type SortValues<T> = Record<string, (row: T) => string | number>;

/**
 * The rows in the order of `sortBy` ("name-asc", "resources-desc"), then by name. A value without a column in `values`
 * keeps the order of the server. With `reverseNames`, a descending order also reverses the names of equal rows.
 */
export function sortRows<T extends { name: string }>(rows: T[], sortBy: string, values: SortValues<T>, reverseNames = false): T[] {
    const [column, direction] = sortBy.split('-');
    const value = values[column];
    if (!value) {
        return rows;
    }
    const order = direction === 'desc' ? -1 : 1;
    const compare = (first: string | number, second: string | number): number =>
        typeof first === 'number' ? first - (second as number) : first.localeCompare(second as string);

    return [...rows].sort((first, second) => order * compare(value(first), value(second)) || (reverseNames ? order : 1) * first.name.localeCompare(second.name));
}

/** The pages of a list that pages in the browser, for ClientPagination. Call it during component initialisation. */
export function listPages<T>(rows: () => T[], initialPageSize = 12) {
    let page = $state(1);
    let pageSize = $state(initialPageSize);
    const totalPages = $derived(Math.max(1, Math.ceil(rows().length / pageSize)));
    // Like the getter of the Blade pages, the page moves back when the list gets shorter.
    $effect(() => {
        if (page > totalPages) {
            page = totalPages;
        }
    });
    const start = $derived((Math.min(page, totalPages) - 1) * pageSize);
    const shown = $derived(rows().slice(start, start + pageSize));

    return {
        /** The rows of the current page. */
        get shown(): T[] { return shown; },
        get page(): number { return page; },
        set page(value: number) { page = value; },
        get totalPages(): number { return totalPages; },
        /** ClientPagination hides it for an empty list. */
        get summary(): string { return `${start + 1}-${start + shown.length} of ${rows().length}`; },
        toFirst(): void { page = 1; },
        resize(size: number): void {
            pageSize = size;
            page = 1;
        },
    };
}
