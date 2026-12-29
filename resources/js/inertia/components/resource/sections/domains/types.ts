import type { DomainConflict } from '@/components/shared/DomainConflictModal.svelte';
import type { DomainParts } from '@/components/ui/DomainInput.svelte';
import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

/** The values of a domain row that both Domains tables show. */
export type BaseDomainRow = {
    url: string;
    publicUrl: string;
    faviconUrl: string | null;
    dnsStatus: 'ok' | 'failed' | 'skipped' | 'checking' | 'pending' | string;
    dnsMessage: string;
    internalPort: number | null;
    hasPortOverride: boolean;
    isNoindexed: boolean;
    domainKey: string;
    editingParts: DomainParts;
    direction: 'both' | 'www' | 'non-www' | string;
    forceHttps: boolean;
};

/** One row of the application domains (DomainsSection::view(), partials/domain-row.blade.php). */
export type DomainRow = BaseDomainRow & {
    service: string | null;
    inheritedPort: number | null;
};

/** One row of the service domains (ServiceDomainsSection::rowsView(), service/partials/domain-table.blade.php). */
export type ServiceDomainRow = BaseDomainRow & {
    serviceApplicationId: number;
    serviceName: string | null;
    serviceLabel: string;
    /** The endpoint (Garage, MinIO, Logto) that the domain routes to. */
    endpointKey: string | null;
    endpointLabel: string | null;
};

export type DnsHint = { type: string; name: string; value: string; isPublic: boolean };

export type DnsProposal = {
    hostname: string;
    zoneId: number;
    zone: string;
    credential: string;
    target: string | null;
    managed: boolean;
};

/** AnswersDomainActions::dnsView(). */
export type DnsView = {
    canUpdate: boolean;
    serverIp: string | null;
    domainConnectAvailable: boolean;
    cloudflare: { hosts: string[]; ip: string };
    dnsHints: DnsHint[];
    dnsCopyText: string;
    noPublicAddressMessage: string;
};

/** AnswersDomainActions::dnsUrls(). */
export type DnsUrls = {
    dnsProposals: string;
    dnsCreate: string;
    dnsReplace: string;
    dnsFinished: string;
    cloudflareOpen: string;
    cloudflareApply: string;
};

/** The section URLs that both Domains sections have. */
export type DomainUrls = DnsUrls & {
    add: string;
    generate: string;
    update: string;
    regenerate: string;
    remove: string;
    checkDns: string;
    setting: string;
    poll: string;
};

/** DomainsSection::view(). */
export type DomainsView = DnsView & {
    isCompose: boolean;
    labelsAreWritable: boolean;
    composeServices: string[];
    isForceHttpsEnabled: boolean;
    isPermanentRedirectEnabled: boolean;
    rows: DomainRow[];
};

export type DomainsSectionProps = {
    view: DomainsView;
    /** The Ingress options card: only an application with a domain has it. */
    ingress?: import('./IngressOptions.svelte').IngressOptionsProps | null;
    labelsUrl: string;
    urls: DomainUrls;
};

export type ServiceApp = {
    id: number;
    name: string;
    label: string;
    image: string | null;
    requiredPort: number | null;
    /** The endpoints of a Garage, MinIO, or Logto application; empty for any other. */
    endpoints: { value: string; label: string }[];
    forceHttps: boolean;
    permanentRedirect: boolean;
    direction: string;
};

/** ServiceDomainsSection::props(). */
export type ServiceDomainsSectionProps = {
    view: DnsView & { serviceApps: ServiceApp[]; rows: ServiceDomainRow[] };
    urls: DomainUrls;
};

/** AnswersDomainActions::answer(). */
export type DomainAnswer = {
    events: string[];
    errors: Record<string, string>;
    saved: boolean;
    conflicts: DomainConflict[] | null;
    dnsProvider: {
        open: boolean | null;
        proposals: DnsProposal[] | null;
        conflicts: Record<string, { current: string; proposed: string }>;
    };
    openUrls: string[];
};

/** The dialog that a save opens for a port that is not the expected one: of an application, or of a service. */
export type DomainSaveAnswer = {
    portWarning?: number | null;
    portRequirement?: { required: number; requested: number | null } | null;
};

/** The form of the Domain settings dialog that both sections have. */
export type DomainEdit = {
    domainKey: string;
    parts: DomainParts;
    partsChanged: boolean;
    indexing: string;
    redirect: string;
    originalRedirect: string;
    wasRegenerated: boolean;
    generatedHost: string | null;
};

/** Livewire Domains::serviceRedirectWireKey(). */
export const serviceRedirectWireKey = (serviceName: string): string => serviceName.replaceAll('.', '__dot__');

/** The domain input as the endpoints take it. */
export const partsForServer = (parts: DomainParts): Record<string, string> => ({
    scheme: String(parts.scheme ?? 'https'),
    host: String(parts.host ?? ''),
    port: parts.port === null || parts.port === undefined ? '' : String(parts.port),
    path: String(parts.path ?? ''),
});

export const emptyParts = (): DomainParts => ({ scheme: 'https', host: '', port: '', path: '' });

/** The URL of a domain input, for the DNS candidates (Livewire newDomain / editingDomain). */
export const partsUrl = (parts: DomainParts): string => {
    const host = String(parts.host ?? '').trim();
    if (!host) {
        return '';
    }
    const port = parts.port === null || parts.port === undefined || parts.port === '' ? '' : `:${parts.port}`;

    return `${parts.scheme ?? 'https'}://${host}${port}${parts.path ?? ''}`;
};

/** The badge of a DNS check. */
export function dnsBadge(status: string): { label: string; type: StatusBadgeType } {
    const type = ({ ok: 'success', failed: 'error', skipped: 'warning' } as Record<string, StatusBadgeType>)[status] ?? 'neutral';
    const label = ({ ok: 'DNS matches', failed: 'DNS mismatch', skipped: 'DNS skipped', checking: 'Checking DNS...', pending: 'Not checked' } as Record<string, string>)[status] ?? 'DNS unknown';

    return { label, type };
}

/** The "Domain redirect" text of a www redirect. */
export const redirectLabel = (redirect: string): string =>
    redirect === 'www' ? 'non-www → www' : redirect === 'non-www' ? 'www → non-www' : 'Disabled';
