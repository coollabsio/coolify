import { router } from '@inertiajs/svelte';
import { onDestroy, untrack } from 'svelte';
import { listenTeamEvent } from '@/components/server/api';
import { submitJson } from '@/lib/http';
import { onPropReload } from '@/lib/propReload';
import { currentTeamId } from '@/lib/realtime';
import { sectionRequest } from '../../section';
import { partsForServer, type BaseDomainRow, type DnsProposal, type DnsView, type DomainAnswer, type DomainEdit, type DomainSaveAnswer, type DomainUrls } from './types';

type Request = { url: string; data: Record<string, unknown>; busy: string };
type DomainsView = DnsView & { rows: BaseDomainRow[] };

/**
 * wire:poll.2000ms="pollDnsChecks" while a DNS check runs: one poll at a time, and none while an action runs.
 * Call it during component initialisation.
 */
export function pollDnsChecks(checking: () => string[], isBusy: () => boolean, poll: (checking: string[]) => Promise<unknown>): void {
    const active = $derived(checking().length > 0);
    let polling = false;
    $effect(() => {
        if (!active) {
            return;
        }
        const timer = setInterval(() => {
            if (isBusy() || polling) {
                return;
            }
            polling = true;
            void poll(checking()).finally(() => (polling = false));
        }, 2000);

        return () => clearInterval(timer);
    });
}

/**
 * The requests of a Domains section (application or service) and the state that the server does not keep between
 * them: the running action, the confirmation dialogs (domain conflicts, port), and the DNS dialogs. Requests run one
 * after the other, like the Livewire requests of one component. After each answer the section props are reloaded,
 * and the layout too when the configuration changed (the configuration checker of the heading). Create it during
 * component initialisation.
 */
export class DomainsClient<V extends DomainsView = DomainsView> {
    /** The view of the section props; a DNS poll replaces its rows. */
    view = $state() as V;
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
    #confirmingConflict = false;

    constructor(
        private readonly props: () => { view: V; urls: DomainUrls },
        /** The domains typed into the add or edit form (Livewire domainFormInputs()). */
        private readonly candidates: () => string[],
        /** The parts of a save answer that only the section has: field errors, closed dialogs, the port dialog. */
        private readonly applySave: (answer: (DomainAnswer & DomainSaveAnswer) | null) => void,
    ) {
        this.view = props().view;
        onPropReload('sectionProps', () => {
            this.view = this.props().view;
        });
        pollDnsChecks(
            () => this.view.rows.filter((row) => row.dnsStatus === 'checking').map((row) => row.domainKey),
            () => this.busy !== null,
            (checking) => this.enqueue(async () => {
                const result = await submitJson<{ rows: V['rows'] }>(this.urls().poll, { checking }, { quiet: true });
                if (result.ok && result.body?.rows) {
                    this.view.rows = result.body.rows;
                }
            }),
        );
        this.#listen();
        this.#watchConflictDialog();
    }

    private readonly urls = (): DomainUrls => this.props().urls;

    /**
     * Livewire DnsRecordConfigurationFinished listener (echo-private:team.{id}): the browser passes the payload on.
     * Members without update access also receive the event and ignore it, as dnsRecordConfigurationFinished() does.
     */
    #listen(): void {
        const teamId = currentTeamId();
        onDestroy(listenTeamEvent(teamId, 'DnsRecordConfigurationFinished', (event) => {
            if (this.view.canUpdate) {
                void this.send('dnsRecordConfigurationFinished', this.urls().dnsFinished, { event });
            }
        }));
    }

    /** Proceed sends the save again with `force`; Cancel and Escape forget it (updatedShowDomainConflictModal). */
    #watchConflictDialog(): void {
        $effect(() => {
            if (this.conflictOpen) {
                return;
            }
            untrack(() => {
                if (this.#confirmingConflict) {
                    this.#confirmingConflict = false;
                    this.conflicts = [];
                    void this.confirm({ force: true });
                } else if (this.conflicts.length > 0) {
                    this.conflicts = [];
                    this.cancel();
                }
            });
        });
    }

    /** "Proceed anyway" of the domain conflict dialog, which closes itself. */
    proceed = (): void => {
        this.#confirmingConflict = true;
    };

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
    async save(busy: string, url: string, data: Record<string, unknown>): Promise<void> {
        this.pending = { url, data, busy };
        this.applySave(await this.send<DomainSaveAnswer>(busy, url, data));
    }

    /** Sends the last save again with the confirmation flags. */
    async confirm(flags: { force?: boolean; forcePort?: boolean }): Promise<void> {
        if (this.pending) {
            await this.save(this.pending.busy, this.pending.url, { ...this.pending.data, ...flags });
        }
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

    /** Saves the Domain settings dialog; `extra` has the fields that only the section has. */
    update(edit: DomainEdit, extra: Record<string, unknown> = {}): Promise<void> {
        return this.save('updateDomain', this.urls().update, {
            domainKey: edit.domainKey,
            parts: partsForServer(edit.parts),
            partsChanged: edit.partsChanged,
            indexing: edit.indexing,
            redirect: edit.redirect,
            originalRedirect: edit.originalRedirect,
            wasRegenerated: edit.wasRegenerated,
            generatedHost: edit.generatedHost,
            ...extra,
        });
    }

    /** "Regenerate hostname" of the Domain settings dialog. Resolves to whether `edit` has a new host. */
    async regenerateHost(edit: DomainEdit): Promise<boolean> {
        const answer = await this.send<{ generatedHost: string | null; host: string | null }>('regenerateEditingDomain', this.urls().regenerate, {
            domainKey: edit.domainKey,
            host: String(edit.parts.host ?? ''),
        });
        if (!answer?.generatedHost) {
            return false;
        }
        edit.generatedHost = answer.generatedHost;
        edit.parts = { ...edit.parts, host: answer.host ?? answer.generatedHost };
        edit.partsChanged = true;
        edit.wasRegenerated = true;

        return true;
    }

    /** Checks the DNS of one domain, or of all with null. */
    checkDns(domainKey: string | null): Promise<unknown> {
        return this.send(domainKey === null ? 'checkAllDns' : `checkDomainDns-${domainKey}`, this.urls().checkDns, { domainKey });
    }

    async remove(domainKey: string, selectedActions: string[]): Promise<true> {
        await this.send('removeDomainByKey', this.urls().remove, { domainKey, selectedActions });

        return true;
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
