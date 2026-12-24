/**
 * Data and rules of the global search (livewire/global-search.blade.php). Web\SearchController serves the data;
 * the filters run in the browser, as the Alpine getters of the Livewire palette do.
 */

import { vulnerabilitySearchItem } from '../../../../page-globals.js';

/** App\Actions\Search\BuildSearchIndex: a page or a resource of the session team. */
export type SearchItem = {
    name: string;
    type: string;
    subtype?: string;
    /** The label of a cluster entry (App\Support\ClusterSearchItems). */
    badge?: string;
    /** The keys of its settings pages in `clusterPages`. */
    pages?: string[];
    description?: string | null;
    link: string;
    project?: string | null;
    environment?: string | null;
    search_text: string;
};

/** App\Actions\Search\BuildCreatableItems: a "new" item. */
export type CreatableItem = {
    name: string;
    description: string;
    type: string;
    category: string;
    quickcommand?: string;
    component?: string;
    route?: string;
    resourceType?: string;
    logo?: string;
    logo_cdn_url?: string;
    logo_default_url?: string;
    amd_only?: boolean;
    arm_only?: boolean;
    outdated?: boolean;
};

/** currentPageSearchItems() of resources/js/page-globals.js: the sidebar pages and sections of the open page. */
export type { PageSearchItem as PageItem } from '../../../../page-globals.js';

export type SearchUrls = {
    vulnerabilities: string;
    serverCreate: string;
    canvas: string;
    clusterServerCreate: string;
};

/** The settings pages of cluster entries, by entry type (App\Support\ClusterSearchItems::pageRegistry()). */
export type ClusterPages = Record<string, Record<string, { label: string; keywords: string; path: string }>>;

/** Web\\SearchController::index(). `developerCommands`: the local environment (the Server Timing HUD command). */
export type SearchIndex = { searchable: SearchItem[]; creatable: CreatableItem[]; clusterPages: ClusterPages; urls: SearchUrls; developerCommands: boolean };

export type ServerOption = { id: number; name: string; description: string | null };
/** A cluster or a cluster server, listed with the Docker servers. */
export type ClusterTarget = { kind: 'cluster' | 'server'; uuid: string; name: string; description: string };
export type DestinationOption = { uuid: string; name: string; network: string };
export type NamedOption = { uuid: string; name: string; description: string | null };

/** A step of Web\SearchController: the options, or the message of the error toast. */
export type StepResult<T> = { items: T[] } | { error: string };

const BASE = '/shell/search';

function csrfToken(): string {
    return document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '';
}

/** A refused request: the message of the JSON answer (for example "This action is unauthorized."), else the status. */
async function requestError(response: Response): Promise<Error> {
    const body = (await response.json().catch(() => null)) as { message?: unknown } | null;

    return new Error(typeof body?.message === 'string' && body.message !== '' ? body.message : `${response.status}`);
}

async function getJson<T>(path: string, query: Record<string, string | number> = {}): Promise<T> {
    const params = new URLSearchParams(Object.entries(query).map(([key, value]) => [key, String(value)]));
    const response = await fetch(`${BASE}${path}${params.size ? `?${params}` : ''}`, {
        headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' },
    });
    if (!response.ok) {
        throw await requestError(response);
    }
    return (await response.json()) as T;
}

/** A POST to Web\SearchController. A 422 answer carries the message of the error toast. */
export async function postJson(path: string, body: Record<string, unknown>): Promise<{ redirect?: string; message?: string }> {
    const response = await fetch(`${BASE}${path}`, {
        method: 'POST',
        headers: {
            Accept: 'application/json',
            'Content-Type': 'application/json',
            'X-Requested-With': 'XMLHttpRequest',
            'X-CSRF-TOKEN': csrfToken(),
        },
        body: JSON.stringify(body),
    });
    if (!response.ok && response.status !== 422) {
        throw await requestError(response);
    }
    return (await response.json()) as { redirect?: string; message?: string };
}

export const loadIndex = (): Promise<SearchIndex> => getJson<SearchIndex>('');
export const loadServers = (type: string): Promise<{ items: ServerOption[]; clusterTargets: ClusterTarget[] }> => getJson('/servers', { type });
export const loadDestinations = (server: number): Promise<StepResult<DestinationOption>> => getJson('/destinations', { server });
export const loadProjects = (): Promise<StepResult<NamedOption>> => getJson('/projects');
export const loadEnvironments = (project: string): Promise<StepResult<NamedOption>> => getJson('/environments', { project });
/** Web\SearchController::createForm(): the props of a create dialog (storage, private key, GitHub App). */
export const loadCreateForm = <T>(type: 'storage' | 'private-key' | 'source'): Promise<T> => getJson(`/create-form/${type}`);

/** The "new …" commands that start an item at once (the exactMatchCommands of the Livewire palette). */
export const EXACT_MATCH_COMMANDS = [
    'new project', 'new server', 'new cluster server', 'new team', 'new storage', 'new s3',
    'new private key', 'new privatekey', 'new key',
    'new github app', 'new github', 'new source', 'new canvas',
    'new public', 'new public git', 'new public repo', 'new public repository',
    'new private github', 'new private gh', 'new private deploy', 'new deploy key',
    'new dockerfile', 'new docker compose', 'new compose', 'new docker image', 'new image',
    'new postgresql', 'new postgres', 'new mysql', 'new mariadb',
    'new redis', 'new valkey', 'new keydb', 'new dragonfly', 'new mongodb', 'new mongo', 'new clickhouse', 'new influxdb', 'new influx', 'new sqlite',
];

export function exactMatchItem(creatable: CreatableItem[], trimmed: string): CreatableItem | undefined {
    if (!EXACT_MATCH_COMMANDS.includes(trimmed)) {
        return undefined;
    }
    return creatable.find((item) => {
        const itemSearchText = `new ${item.name}`.toLowerCase();
        const itemType = `new ${item.type}`.toLowerCase();
        const itemTypeWithSpaces = item.type ? `new ${item.type.replace(/-/g, ' ')}` : '';
        return itemSearchText === trimmed
            || itemType === trimmed
            || itemTypeWithSpaces === trimmed
            || (item.quickcommand !== undefined && item.quickcommand.toLowerCase().includes(trimmed));
    });
}

export function searchResults(items: SearchItem[], clusterPages: ClusterPages, searchQuery: string, vulnerabilitiesUrl: string | null): SearchItem[] {
    const query = searchQuery.toLowerCase().trim();
    const matches = items.filter((item) => item.search_text && item.search_text.toLowerCase().includes(query));
    // The settings pages of a cluster entry, like nginx > Domains, match its name or the page words
    // and follow the resources. The pages of the entry named exactly like the query come first.
    const pages = items.flatMap((item) => (item.pages ?? []).flatMap((key) => {
        const page = clusterPages[item.type]?.[key];
        return page ? [{
            name: `${item.name} > ${page.label}`,
            exact: item.name.toLowerCase() === query,
            type: 'navigation',
            link: item.link + page.path,
            project: item.project,
            environment: item.environment,
            search_text: `${item.name} ${page.label} ${page.keywords}`.toLowerCase(),
        }] : [];
    })).filter((page) => page.search_text.includes(query))
        .sort((a, b) => Number(b.exact) - Number(a.exact));
    const results: SearchItem[] = [...matches, ...pages].slice(0, 20);

    // A vulnerability ID opens the Security page with that search (resources/js/vulnerability-search.js).
    const vulnerability = vulnerabilitySearchItem(searchQuery, vulnerabilitiesUrl);
    return vulnerability ? [vulnerability, ...results].slice(0, 20) : results;
}

export function filterCreatable(items: CreatableItem[], searchQuery: string): CreatableItem[] {
    const query = searchQuery.toLowerCase().trim();
    if (query === 'new') {
        return items;
    }
    return items.filter((item) => {
        const searchText = `${item.name} ${item.description} ${item.type} ${item.category}`.toLowerCase();
        if (query.startsWith('new ')) {
            return searchText.includes(query.substring(4)) || searchText.includes(query);
        }
        return searchText.includes(query);
    });
}

export function groupByCategory(items: CreatableItem[]): [string, CreatableItem[]][] {
    const grouped: Record<string, CreatableItem[]> = {};
    for (const item of items) {
        (grouped[item.category || 'Other'] ??= []).push(item);
    }
    return Object.entries(grouped);
}

/** The badge text of a result (the x-show spans of the Livewire palette). */
export function typeBadge(result: SearchItem): string {
    switch (result.type) {
        case 'navigation': return 'Navigation';
        case 'application': return 'Application';
        case 'service': return 'Service';
        case 'database': return result.subtype ? result.subtype.charAt(0).toUpperCase() + result.subtype.slice(1) : 'Database';
        case 'server': return 'Server';
        case 'project': return 'Project';
        case 'environment': return 'Environment';
        default: return result.badge ?? '';
    }
}
