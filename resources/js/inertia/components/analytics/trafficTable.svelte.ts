/**
 * Client-side sort and paging of the traffic lists (resources/js/traffic-table.js). Each row carries its sort
 * values in `sort`. Pinned rows (the "Other" remainder, servers without metrics) stay last in each sort, then rows
 * without a value. Hidable rows (container tooling user agents) are left out until `showHidden` is on.
 */
export type SortValue = string | number | null | undefined;
export type TrafficRow = { key: string; sort: Record<string, SortValue>; pinned?: boolean; hidable?: boolean };
export type SortDir = 'asc' | 'desc';

function compareValues(a: SortValue, b: SortValue): number {
    if (typeof a === 'number' && typeof b === 'number') {
        return a - b;
    }

    return String(a).localeCompare(String(b), undefined, { numeric: true, sensitivity: 'base' });
}

export type TrafficTable<T extends TrafficRow> = {
    readonly per: number;
    readonly key: string;
    readonly dir: SortDir;
    readonly showHidden: boolean;
    readonly hiddenCount: number;
    readonly total: number;
    /** The page clamps to the last page when the rows shrink (resort() of traffic-table.js). */
    readonly currentPage: number;
    readonly shown: T[];
    /** Text columns start ascending, number columns descending. */
    sortBy(next: string, firstDir?: SortDir): void;
    toggleHidden(): void;
    /** 'asc', 'desc', or null when the list is sorted by another column. */
    sortedBy(column: string): SortDir | null;
    previous(): void;
    next(): void;
};

/** Call during component initialisation; `rows` is read reactively. */
export function createTrafficTable<T extends TrafficRow>(rows: () => T[], options: { per?: number; key?: string; dir?: SortDir } = {}): TrafficTable<T> {
    const per = options.per ?? 10;
    let page = $state(0);
    let key = $state(options.key ?? 'requests');
    let dir = $state<SortDir>(options.dir ?? 'desc');
    let showHidden = $state(false);

    const hiddenCount = $derived(rows().filter((row) => row.hidable).length);
    const sorted = $derived.by(() => {
        const sign = dir === 'asc' ? 1 : -1;

        return rows()
            .filter((row) => showHidden || !row.hidable)
            .map((row, index) => {
                const value = row.sort[key] ?? null;

                return { row, index, pinned: row.pinned ? 1 : 0, missing: value === null ? 1 : 0, value };
            })
            .sort((a, b) => a.pinned - b.pinned || a.missing - b.missing || compareValues(a.value, b.value) * sign || a.index - b.index)
            .map((entry) => entry.row);
    });
    const total = $derived(sorted.length);
    const currentPage = $derived(Math.min(page, Math.max(0, Math.ceil(total / per) - 1)));
    const shown = $derived(sorted.slice(currentPage * per, (currentPage + 1) * per));

    return {
        per,
        get key() { return key; },
        get dir() { return dir; },
        get showHidden() { return showHidden; },
        get hiddenCount() { return hiddenCount; },
        get total() { return total; },
        get currentPage() { return currentPage; },
        get shown() { return shown; },
        sortBy(next, firstDir = 'desc') {
            if (key === next) {
                dir = dir === 'desc' ? 'asc' : 'desc';
            } else {
                key = next;
                dir = firstDir;
            }
            page = 0;
        },
        toggleHidden() {
            showHidden = !showHidden;
            page = 0;
        },
        sortedBy(column) {
            return key === column ? dir : null;
        },
        previous() {
            page = Math.max(0, currentPage - 1);
        },
        next() {
            page = Math.min(Math.ceil(total / per) - 1, currentPage + 1);
        },
    };
}
