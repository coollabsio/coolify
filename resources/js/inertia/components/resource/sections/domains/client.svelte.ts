import { router } from '@inertiajs/svelte';
import { sectionRequest } from '../../section';
import type { DnsUrls, DomainAnswer, DnsProposal } from './types';

type Request = { url: string; data: Record<string, unknown>; busy: string };

/**
 * The requests of a Domains section (application or service) and the state that the server does not keep between
 * them: the running action, the confirmation dialogs (domain conflicts, port), and the DNS dialogs. Requests run one
 * after the other, like the Livewire requests of one component. After each answer the section props are reloaded,
 * and the layout too when the configuration changed (the configuration checker of the heading).
 */
export class DomainsClient {
    busy = $state<string | null>(null);

    /** The domain conflicts of the last save (Livewire showDomainConflictModal). */
    conflicts = $state<NonNullable<DomainAnswer['conflicts']>>([]);
    conflictOpen = $state(false);

    /** The DNS provider dialog (dns-provider-management.blade.php). */
    dnsProviderOpen = $state(false);
    proposals = $state<DnsProposal[]>([]);
    dnsConflicts = $state<Record<string, { current: string; proposed: string }>>({});

    /** The DNS entries dialog and the Cloudflare dialog (cloudflare-autoconfigure.blade.php). */
    recordsOpen = $state(false);
    cloudflareOpen = $state(false);
    cloudflareHosts = $state<string[]>([]);

    /** The last save, which a confirmation sends again with `force` / `forcePort`. */
    pending: Request | null = null;

    #queue: Promise<unknown> = Promise.resolve();

    constructor(
        private readonly urls: () => DnsUrls,
        /** The domains typed into the add or edit form (Livewire domainFormInputs()). */
        private readonly candidates: () => string[] = () => [],
    ) {}

    enqueue<T>(task: () => Promise<T>): Promise<T> {
        const next = this.#queue.then(task, task);
        this.#queue = next.catch(() => undefined);

        return next;
    }

    /**
     * Sends an action and applies the parts of the answer that both sections share. Returns the answer, or null for
     * a failed request (its error toast is shown already).
     */
    send<T extends object = object>(busy: string, url: string, data: Record<string, unknown> = {}): Promise<(DomainAnswer & T) | null> {
        return this.enqueue(async () => {
            this.busy = busy;
            try {
                const result = await sectionRequest<DomainAnswer & T>(url, data, { reload: [] });
                if (!result.body || (!result.ok && Object.keys(result.errors).length === 0)) {
                    return null;
                }
                if (!result.ok) {
                    // A 422 of the request validation: the fields of the form.
                    return { ...(result.body as object), errors: result.errors } as DomainAnswer & T;
                }
                this.apply(result.body);

                return result.body;
            } finally {
                this.busy = null;
            }
        });
    }

    /** A save that may need a confirmation (domain conflicts, port); the confirmation repeats it with a flag. */
    save<T extends object = object>(busy: string, url: string, data: Record<string, unknown>): Promise<(DomainAnswer & T) | null> {
        this.pending = { url, data, busy };

        return this.send<T>(busy, url, data);
    }

    /** Sends the last save again with the confirmation flags. */
    confirm<T extends object = object>(flags: { force?: boolean; forcePort?: boolean }): Promise<(DomainAnswer & T) | null> {
        if (!this.pending) {
            return Promise.resolve(null);
        }
        this.pending = { ...this.pending, data: { ...this.pending.data, ...flags } };

        return this.send<T>(this.pending.busy, this.pending.url, this.pending.data);
    }

    /** A confirmation dialog was cancelled: forget the save and show the saved values again. */
    cancel(): void {
        this.pending = null;
        router.reload({ only: ['sectionProps'] });
    }

    apply(answer: DomainAnswer): void {
        if (answer.conflicts && answer.conflicts.length > 0) {
            this.conflicts = answer.conflicts;
            this.conflictOpen = true;
        }
        if (answer.dnsProvider.proposals !== null) {
            this.proposals = answer.dnsProvider.proposals;
        }
        if (answer.dnsProvider.open !== null) {
            this.dnsProviderOpen = answer.dnsProvider.open;
        }
        this.dnsConflicts = answer.dnsProvider.conflicts;
        if (answer.events.includes('open-dns-records-modal')) {
            this.recordsOpen = true;
        }
        for (const url of answer.openUrls) {
            window.open(url, '_blank', 'noopener,noreferrer');
        }
        router.reload({ only: answer.events.includes('configurationChanged') ? ['sectionProps', 'layout'] : ['sectionProps'] });
    }

    dnsConflict(proposal: DnsProposal): { current: string; proposed: string } | null {
        return this.dnsConflicts[`${proposal.hostname.toLowerCase()}|${proposal.zoneId}`] ?? null;
    }

    /** "Manual records" (Livewire openManualDnsRecords()). */
    openManualDnsRecords(): Promise<unknown> {
        return this.send('openManualDnsRecords', this.urls().dnsProposals);
    }

    /** Recheck of the DNS entries dialog (Livewire recheckDnsRecordsInModal()). */
    async recheckDnsRecords(checkAllUrl: string): Promise<void> {
        this.recordsOpen = true;
        await this.send('recheckDnsRecordsInModal', checkAllUrl);
        this.recordsOpen = true;
    }

    createDnsRecord(hostname: string, zoneId: number, content?: string): Promise<unknown> {
        return this.send('createManagedDnsRecord', this.urls().dnsCreate, { hostname, zoneId, content: content ?? null });
    }

    replaceDnsRecord(hostname: string, zoneId: number): Promise<unknown> {
        return this.send('replaceManagedDnsRecord', this.urls().dnsReplace, { hostname, zoneId });
    }

    /** The DnsRecordConfigurationFinished team event, passed on to the server (Livewire dnsRecordConfigurationFinished()). */
    dnsRecordConfigurationFinished(event: unknown): Promise<unknown> {
        return this.send('dnsRecordConfigurationFinished', this.urls().dnsFinished, { event });
    }

    async openCloudflare(): Promise<void> {
        const answer = await this.send<{ cloudflareOpen: boolean; cloudflareHosts: string[] }>('openCloudflareAutoconfigureModal', this.urls().cloudflareOpen, { candidates: this.candidates() });
        if (answer) {
            this.cloudflareHosts = answer.cloudflareHosts;
            this.cloudflareOpen = answer.cloudflareOpen;
        }
    }

    async applyCloudflare(): Promise<void> {
        const answer = await this.send<{ cloudflareOpen: boolean }>('applyCloudflareAutoconfigure', this.urls().cloudflareApply, { candidates: this.candidates() });
        if (answer) {
            this.cloudflareOpen = answer.cloudflareOpen;
        }
    }
}
