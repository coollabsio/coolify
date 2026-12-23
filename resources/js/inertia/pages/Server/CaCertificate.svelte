<script lang="ts">
    // livewire/server/ca-certificate/show.blade.php: the CA certificate of the server, its bind mount, and the
    // save and regenerate confirmations.
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import CopyInput from '@/components/ui/CopyInput.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    let { serverLayout, certificate, canView, canUpdate, urls }: {
        serverLayout: ServerLayoutData;
        certificate: { content: string; validity: { status: string; type: StatusBadgeType } | null };
        canView: boolean;
        canUpdate: boolean;
        urls: { save: string; regenerate: string };
    } = $props();

    const savedContent = $derived(certificate.content);
    // The edited certificate (wire:model certificateContent). It follows the saved certificate after a save or a
    // regenerate, and keeps the edit after a refused save, like the Livewire property.
    let certificateContent = $state('');
    $effect.pre(() => {
        certificateContent = savedContent;
    });
    let showCertificate = $state(false);
</script>

<ServerLayout {serverLayout} activeMenu="ca-certificate">
    <div class="application-settings-form flex w-full flex-col gap-6">
        <SettingsSection id="server-ca-overview-section" title="CA certificate" helper="Manage the certificate authority used to sign database certificates on this server.">
            {#snippet actions()}
                {#if certificate.validity}
                    <StatusBadge status={certificate.validity.status} type={certificate.validity.type} />
                {/if}
            {/snippet}

            <Callout type="info" title="Using this certificate">
                Mount the CA certificate into containers that connect to databases over SSL. Re-deploy affected
                databases and resources after replacing or regenerating it.
                <a class="font-medium underline" href="https://coolify.io/docs/databases/ssl" target="_blank">
                    Read the SSL guide.
                </a>
            </Callout>

            <div class="mt-4">
                <p class="mb-1.5 text-xs font-medium text-neutral-500 dark:text-fg-dim">Read-only bind mount</p>
                <CopyInput text="- /data/coolify/ssl/coolify-ca.crt:/etc/ssl/certs/coolify-ca.crt:ro" />
            </div>
        </SettingsSection>

        <SettingsSection id="server-ca-content-section" title="Certificate content" helper="Review or replace the PEM certificate stored on this server.">
            {#snippet actions()}
                <div class="flex items-center gap-2">
                    {#if canView}
                        <Button type="button" onclick={() => (showCertificate = !showCertificate)}>
                            {showCertificate ? 'Hide certificate' : 'Show certificate'}
                        </Button>
                    {/if}
                    {#if canUpdate}
                        <ModalConfirmation
                            title="Confirm changing of CA Certificate?"
                            buttonTitle="Save certificate"
                            actions={[
                                'This overwrites /data/coolify/ssl/coolify-ca.crt with your custom certificate.',
                                'Database certificates on this server will be regenerated and signed with the custom CA.',
                                'You must redeploy affected databases and resources.',
                            ]}
                            confirmationText="/data/coolify/ssl/coolify-ca.crt"
                            shortConfirmationLabel="CA Certificate Path"
                            step3ButtonText="Save Certificate"
                            onsubmit={(payload) => submitConfirmation(urls.save, payload, { data: { certificateContent }, only: ['certificate'] })} />
                        <ModalConfirmation
                            title="Confirm Regenerate Certificate?"
                            buttonTitle="Regenerate"
                            actions={[
                                'This replaces the current CA certificate with a newly generated certificate.',
                                'Database certificates on this server will be regenerated and signed with the new CA.',
                                'You must redeploy affected databases and resources.',
                            ]}
                            confirmationText="/data/coolify/ssl/coolify-ca.crt"
                            shortConfirmationLabel="CA Certificate Path"
                            step3ButtonText="Regenerate Certificate"
                            onsubmit={(payload) => submitConfirmation(urls.regenerate, payload, { only: ['certificate'] })} />
                    {/if}
                </div>
            {/snippet}

            {#if showCertificate}
                <Textarea id="certificateContent" bind:value={certificateContent} disabled={!canUpdate} rows={15} label="PEM certificate"
                    placeholder="Paste or edit CA certificate content here…" />
            {:else}
                <div
                    class="flex min-h-72 flex-col items-center justify-center rounded-lg bg-neutral-100/70 px-6 text-center ring-1 ring-neutral-200 dark:bg-black/20 dark:ring-white/[0.08]">
                    <Reicon name="keys" class="size-8 text-neutral-300 dark:text-fg-faint" />
                    <p class="mt-3 text-sm font-medium text-neutral-950 dark:text-fg">Certificate hidden</p>
                    <p class="mt-1 text-xs text-neutral-500 dark:text-fg-dim">
                        Show the certificate to review or edit its contents.
                    </p>
                </div>
            {/if}
        </SettingsSection>
    </div>
</ServerLayout>
