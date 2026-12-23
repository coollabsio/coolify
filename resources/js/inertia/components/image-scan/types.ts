// The JSON of Web\ImageScan\ResourceVulnerabilitiesController (show and packages).
import type { CheckpointStatus } from '@/components/server/CheckpointItem.svelte';
import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

export type CardButton = {
    label: string;
    title: string;
    /** The Livewire call of the confirmation, as data. */
    call: { method: 'rebuild' | 'updateImage' | 'updateImages'; args: string[] };
    actions: string[];
    warning: string;
};

export type CardAction = { key: string; type: string; sentence: string; copy: string | null; button: CardButton | null };

export type WhyEntry = {
    title: string;
    display_id: string;
    link: string | null;
    cvss: string | null;
    cvssNote: string | null;
    severity: string;
    signal: string | null;
    exploited: boolean;
    package: string;
    version: string;
};

export type CardRow = {
    key: string;
    name: string | null;
    ref: string;
    status: string;
    checking: boolean;
    badge: string | null;
    badgeType: StatusBadgeType;
    open: boolean;
    sentence: string;
    attackNote: string | null;
    advice: string | null;
    lines: string[];
    primary: CardAction | null;
    mergedWith: string | null;
    why: WhyEntry[];
    whyMore: number;
    provenance: string | null;
    others: CardAction[];
    moreActions: number;
    versionNotes: { text: string; link: string | null }[];
    filter: string | null;
    override: { service: string; from: string; to: string } | null;
};

export type Card = {
    status: string;
    checking: boolean;
    badge: string | null;
    badgeType: StatusBadgeType;
    header: string | null;
    total: number;
    single: boolean;
    rows: CardRow[];
};

export type FindingRow = {
    key: string;
    id: string;
    url: string | null;
    aliases: { id: string; url: string | null }[];
    likelihood: string | null;
    summary: string;
    package: string;
    version: string;
    fixedIn: string | null;
    severity: string;
    kev: boolean;
    image: string;
    owner: string;
    base: string | null;
    neverAllowed: boolean;
    ignore: { reason: string; expires: string | null } | null;
};

export type PackageGroup = {
    key: string;
    package: string;
    version: string;
    fixed: string | null;
    image: string;
    owner: string;
    severity: string;
    kev: boolean;
    neverAllowed: boolean;
    count: number;
    rows: FindingRow[];
};

export type Pagination = { from: number; to: number; total: number; currentPage: number; lastPage: number };

export type ListState = {
    fixState: string;
    showIgnored: boolean;
    severities: string[];
    images: string[];
    view: 'package' | 'cve';
    search: string;
    perPage: number;
    page: number;
};

export type VulnerabilitiesData = {
    offState: string | null;
    serverName: string;
    serverUrl: string | null;
    canUpdate: boolean;
    eventUuids: string[];
    state: ListState;
    hasScans?: boolean;
    progress?: boolean;
    checkpoints?: { title: string; status: CheckpointStatus }[];
    errorMessages?: { message: string; detail: string | null }[];
    card?: Card | null;
    isApplication?: boolean;
    checkedAt?: { human: string; title: string } | null;
    truncated?: boolean;
    findingCount?: number;
    stateCounts?: Record<string, number>;
    fixStates?: Record<string, string>;
    ignoredCount?: number;
    shownCount?: number;
    grouped?: boolean;
    items?: (FindingRow | PackageGroup)[];
    pagination?: Pagination;
    groupedFindingCount?: number | null;
    imageOptions?: string[];
    showsImage?: boolean;
    isService?: boolean;
    canIgnoreForTeam?: boolean;
    hasFilters?: boolean;
    severityOptions?: string[];
    urls?: Record<'show' | 'export' | 'scan' | 'ignore' | 'updateImage' | 'updateImages' | 'rebuild' | 'removeOverride', string>;
};

export type SbomPackage = { key: string; name: string; version: string; type: string; licenses: string[]; purl: string; image: string };

export type PackagesData = {
    hasScans: boolean;
    eventUuids: string[];
    total: number;
    items: SbomPackage[];
    pagination: Pagination;
    images: string[];
    typeOptions: string[];
    imageOptions: string[];
    showsImage: boolean;
    truncated: boolean;
    downloads: { image: string; cyclonedx: string; spdx: string }[];
};

/** The detail of an Ignore button (the open-ignore-modal event of the Blade page). */
export type IgnoreTarget = { target: string; kind: 'vulnerability' | 'package'; owner: string | null; neverAllowed: boolean };

/** What the ignore modal submits. */
export type IgnoreValues = IgnoreTarget & { scope: string; expires: string; reason: string };

/** The URL of the JSON endpoints of a resource (routes image-scan.vulnerabilities.*). */
export function imageScanUrl(resourceType: string, resourceUuid: string, path: 'vulnerabilities' | 'packages'): string {
    return `/image-scan/${encodeURIComponent(resourceType)}/${encodeURIComponent(resourceUuid)}/${path}`;
}

/** Query parameters as Laravel reads them (arrays as key[]). */
export function toQuery(values: Record<string, string | number | boolean | string[] | null | undefined>): string {
    const params = new URLSearchParams();
    for (const [key, value] of Object.entries(values)) {
        if (Array.isArray(value)) {
            value.forEach((item) => params.append(`${key}[]`, item));
        } else if (value !== null && value !== undefined && value !== '') {
            params.set(key, typeof value === 'boolean' ? (value ? '1' : '0') : String(value));
        }
    }
    return params.toString();
}
