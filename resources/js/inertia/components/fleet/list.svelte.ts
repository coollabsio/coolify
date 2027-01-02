import { requestJson } from '@/lib/http';

/** The list state of a dashboard tab: the search, the page, and the filters. An array is a filter of the Filter menu. */
export type FleetListState = { search: string; page: number; perPage: number };

export type FleetListing<S extends FleetListState = FleetListState> = {
    state: S;
    pagination: { from: number; to: number; total: number; currentPage: number; lastPage: number };
};

/** Puts `query` in the address, in place of the parameters that start with one of `keys`. Other parameters stay. */
export function replaceQuery(query: URLSearchParams, keys: string[]): void {
    for (const [key, value] of new URLSearchParams(window.location.search)) {
        if (!keys.some((own) => key === own || key.startsWith(`${own}[`))) {
            query.append(key, value);
        }
    }
    const search = query.toString();
    window.history.replaceState(window.history.state, '', `${window.location.pathname}${search ? `?${search}` : ''}`);
}

/**
 * The list of a dashboard tab that the server filters, sorts, and pages (Backups, Security, Vulnerabilities). Each
 * answer of `url` replaces `data`; the search text stays as typed.
 */
export class FleetList<S extends FleetListState, D extends FleetListing<S>> {
    data = $state() as D;
    state = $state() as S;
    loading = $state(false);

    #requestId = 0;
    #searchTimer: ReturnType<typeof setTimeout> | undefined;

    constructor(
        listing: D,
        private readonly url: string,
        /** The filters that are #[Url] properties of the Livewire component: they are in the address. */
        private readonly addressFilters: (keyof S & string)[],
    ) {
        this.data = listing;
        this.state = { ...listing.state };
    }

    /** The filters of the Filter menu. */
    get #filters(): [string, string[]][] {
        return Object.entries<unknown>(this.state).filter((entry): entry is [string, string[]] => Array.isArray(entry[1]));
    }

    get activeCount(): number {
        return this.#filters.reduce((count, [, values]) => count + values.length, 0);
    }

    isSelected(filter: string, value: string): boolean {
        return this.#filters.some(([key, values]) => key === filter && values.includes(value));
    }

    toggle(filter: string, value: string): void {
        for (const [key, values] of this.#filters) {
            if (key === filter) {
                this.#set(key, values.includes(value) ? values.filter((item) => item !== value) : [...values, value]);
            }
        }
        this.reload();
    }

    resetFilters(): void {
        for (const [key] of this.#filters) {
            this.#set(key, []);
        }
        this.reload();
    }

    /** Loads the first page. */
    reload = (): void => {
        this.state.page = 1;
        void this.load();
    };

    onSearch = (): void => {
        clearTimeout(this.#searchTimer);
        this.#searchTimer = setTimeout(this.reload, 300);
    };

    goTo(page: number): void {
        this.state.page = Math.max(1, page);
        void this.load();
    }

    setPageSize(size: number): void {
        if (size !== this.state.perPage) {
            this.state.perPage = size;
            this.reload();
        }
    }

    async load(quiet = false): Promise<void> {
        const id = ++this.#requestId;
        this.loading = true;
        this.#syncAddress();
        try {
            const query = this.#addressParams();
            for (const [key, values] of this.#filters) {
                if (!this.addressFilters.some((filter) => filter === key)) {
                    values.forEach((value) => query.append(`${key}[]`, value));
                }
            }
            query.set('page', String(this.state.page));
            query.set('perPage', String(this.state.perPage));
            const next = await requestJson<D>(`${this.url}?${query}`, { quiet });
            if (next && id === this.#requestId) {
                this.data = next;
                this.state = { ...next.state, search: this.state.search };
            }
        } finally {
            if (id === this.#requestId) {
                this.loading = false;
            }
        }
    }

    #set(filter: string, values: string[]): void {
        this.state = { ...this.state, [filter]: values };
    }

    #addressParams(): URLSearchParams {
        const query = new URLSearchParams();
        if (this.state.search !== '') {
            query.set('search', this.state.search);
        }
        for (const filter of this.addressFilters) {
            const value: unknown = this.state[filter];
            if (Array.isArray(value)) {
                value.forEach((item, index) => query.set(`${filter}[${index}]`, String(item)));
            } else if (value) {
                query.set(filter, '1');
            }
        }

        return query;
    }

    // The page of WithPagination is in the address too (?page=N, not for the first page).
    #syncAddress(): void {
        const query = this.#addressParams();
        if (this.state.page > 1) {
            query.set('page', String(this.state.page));
        }
        replaceQuery(query, ['search', 'page', ...this.addressFilters]);
    }
}
