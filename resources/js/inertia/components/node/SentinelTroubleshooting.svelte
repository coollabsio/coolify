<script lang="ts" module>
    /** NodeSentinelPage::sentinel() `management`: only for a user who manages Sentinel. */
    export type SentinelManagement = {
        reconnectTimeout: string;
        lastUpgrade: { version: string; status: string; type: StatusBadgeType; error: string | null } | null;
        coolifyEndpoint: string;
        controlEndpoint: string;
        trustBundle: string;
        trustBundleError: string | null;
        /** The instance-wide Flux certificate: only for an instance admin. */
        certificate: { expiresAt: string | null; expiresOn: string | null; expiresIn: string | null; renewBeforeDays: number; trustUrl: string } | null;
    };
</script>

<script lang="ts">
    // The "Troubleshooting" card of livewire/node/partials/sentinel.blade.php.
    import type { Snippet } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

    let { management, running, onrun }: { management: SentinelManagement; running: string | null; onrun: (action: string) => Promise<true> } = $props();

    const certificate = $derived(management.certificate);
</script>

{#snippet row(className: string, title: string, description: string, action: Snippet, details?: Snippet)}
    <div class="flex flex-wrap items-center justify-between gap-3 {className}">
        <div class="min-w-0">
            <p class="text-[13px] font-medium text-black dark:text-fg">{title}</p>
            <p class="text-[12px] text-neutral-500 dark:text-fg-dim">{description}</p>
            {@render details?.()}
        </div>
        {@render action()}
    </div>
{/snippet}

{#snippet repairTrust()}
    <Button loading={running === 'repair-trust'} onclick={() => onrun('repair-trust')}>Repair trust</Button>
{/snippet}

{#snippet rotateToken()}
    <ModalConfirmation title="Rotate Sentinel token?" buttonTitle="Rotate token" loading={running === 'rotate-token'}
        actions={[
            'A new token is issued and Sentinel is reinstalled on this server over SSH.',
            'The previous token stops working immediately.',
            'If the server cannot be reached, the previous token is kept.',
        ]}
        confirmWithText={false} confirmWithPassword={false} warningMessage="The control connection drops briefly while Sentinel restarts."
        step2ButtonText="Rotate token" onsubmit={() => onrun('rotate-token')} />
{/snippet}

{#snippet renewCertificate()}
    <ModalConfirmation title="Renew Flux certificate?" buttonTitle="Renew certificate" loading={running === 'renew-certificate'}
        actions={[
            'Coolify issues a new Flux TLS certificate from the current certificate authority.',
            'Flux restarts, and every cluster server of this instance reconnects.',
            'If Flux does not serve the new certificate, the previous certificate is restored.',
        ]}
        confirmWithText={false} confirmWithPassword={false} warningMessage="Cluster servers of all teams lose the control connection briefly."
        step2ButtonText="Renew certificate" onsubmit={() => onrun('renew-certificate')} />
{/snippet}

{#snippet certificateExpiry()}
    {#if certificate}
        <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">
            {#if certificate.expiresAt}
                Expires <span class="font-medium text-neutral-700 dark:text-fg" title={certificate.expiresAt}>{certificate.expiresOn}</span>
                ({certificate.expiresIn}).
            {:else}
                No active certificate.
            {/if}
            Coolify renews it automatically {certificate.renewBeforeDays} days before it expires.
        </p>
    {/if}
{/snippet}

{#snippet endpoint(label: string, value: string)}
    <div class="min-w-0">
        <dt class="text-neutral-500 dark:text-fg-faint">{label}</dt>
        <dd class="mt-0.5 break-all font-mono text-[11px] text-neutral-700 dark:text-fg-dim">{value}</dd>
    </div>
{/snippet}

<SettingsSection id="node-sentinel-troubleshooting-section" title="Troubleshooting" helper="Use these actions when the server is not ready or Sentinel cannot connect.">
    <div class="flex flex-col divide-y divide-neutral-200 dark:divide-white/[0.07]">
        {@render row('pb-4', 'Repair trust', 'Reinstall the Coolify certificate authority on the server when the secure connection is rejected.', repairTrust)}
        {@render row('py-4', 'Rotate token', 'Issue a new Sentinel token and reinstall Sentinel with it. Use this if the token may have leaked.', rotateToken)}
        {#if certificate}
            {@render row('py-4', 'Renew certificate',
                'Instance admins only. Renews the instance-wide Flux TLS certificate used by every cluster server and restarts Flux.',
                renewCertificate, certificateExpiry)}
        {/if}
        <details class="group pt-4">
            <summary class="flex cursor-pointer list-none items-center gap-1.5 text-[12px] font-medium text-neutral-600 dark:text-fg-dim [&::-webkit-details-marker]:hidden">
                <Reicon name="chevron-down" class="size-3 -rotate-90 transition-transform group-open:rotate-0" />
                Connection details
            </summary>
            <dl class="mt-3 grid gap-3 text-[12px] sm:grid-cols-2">
                {@render endpoint('Coolify endpoint', management.coolifyEndpoint)}
                {@render endpoint('Control endpoint', management.controlEndpoint)}
                <div class="min-w-0">
                    <dt class="text-neutral-500 dark:text-fg-faint">Trust bundle</dt>
                    <dd class="mt-0.5 break-all font-mono text-[11px] text-neutral-700 dark:text-fg-dim">
                        {management.trustBundle}
                        {#if certificate}
                            <AppLink href={certificate.trustUrl} class="ml-1 font-sans underline">CA rotation</AppLink>
                        {/if}
                    </dd>
                    {#if management.trustBundleError}
                        <dd class="mt-0.5 text-[11px] text-red-600 dark:text-red-400">{management.trustBundleError}</dd>
                    {/if}
                </div>
            </dl>
        </details>
    </div>
</SettingsSection>
