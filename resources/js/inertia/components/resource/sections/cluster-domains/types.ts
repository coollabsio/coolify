import type { DomainDns, IngressAddress } from '@/components/ui/DnsDomainStatus.svelte';
import type { FormValues } from '@/components/cluster-general/savedForm.svelte';

/** Sections\ClusterDomainsSection::domain(). */
export type ClusterDomain = {
    scheme: 'http' | 'https';
    host: string;
    port: string;
    path: string;
    noindex: boolean;
    displayUrl: string;
    openUrl: string;
    redirectsToHttps: boolean;
    /** Null for an HTTP domain and while the cluster cannot serve HTTPS. */
    badge: HttpsBadge | null;
};

/** App\Support\ClusterDomains::httpsBadge(). */
export type HttpsBadge = { type: 'active' | 'dns' | 'failed' | 'pending'; label: string; tooltip: string };

/** App\Support\ClusterDomainDns::data(). */
export type DnsRecordRow = {
    hostname: string;
    zones: { id: number; zone: string; credential: string; automatic: boolean }[];
    records: { type: string; content: string; owned: boolean }[];
    missing: string[];
    problem: string | null;
    status: 'Manual' | 'Failed' | 'Managed' | 'Choose a provider' | 'Pending' | 'Not created';
    dns: DomainDns;
};

export type ClusterDomainsProps = {
    canUpdate: boolean;
    routes: ClusterDomain[];
    wwwRedirect: 'both' | 'www' | 'non-www';
    forceHttps: boolean;
    permanentRedirect: boolean;
    suggestedDomain: string | null;
    internalDns: { kind: string; name: string; suffix: string; stackAddress: string | null } | null;
    ingress: { addresses: string[]; nodesUrl: string | null; tls: boolean; routesV2: boolean };
    dnsHosts: string[];
    dnsRecords: { addresses: IngressAddress[]; rows: DnsRecordRow[] };
    options: { form: FormValues; supported: boolean } | null;
    urls: Record<'add' | 'update' | 'remove' | 'generate' | 'redirects' | 'internalDns' | 'dnsRecords' | 'options' | 'password', string>;
};
