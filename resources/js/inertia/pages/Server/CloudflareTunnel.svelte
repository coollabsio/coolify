<script lang="ts">
    // livewire/server/cloudflare-tunnel.blade.php (Livewire\Server\CloudflareTunnel): enable a tunnel through the
    // Cloudflare API, with an existing tunnel token, or mark a manual setup; update or disable it. The setup and the
    // update show their activity in a logs dialog.
    import { router } from '@inertiajs/svelte';
    import IntegrationTokenCreateForm from '@/components/security/IntegrationTokenCreateForm.svelte';
    import { postAction, succeeded } from '@/components/server-proxy/action';
    import ActivityLog from '@/components/server/ActivityLog.svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Collapsible from '@/components/ui/Collapsible.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import ProcessDialog from '@/components/ui/ProcessDialog.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { onTeamEvent } from '@/lib/realtime';

    type Option = { value: number; label: string };

    let { serverLayout, isFunctional, canUpdate, canCreateToken, tunnel, tunnelTokens, hasCloudflareTokens, dnsConflict: initialConflict, tokenCreate, urls }: {
        serverLayout: ServerLayoutData;
        isFunctional: boolean;
        canUpdate: boolean;
        canCreateToken: boolean;
        tunnel: { enabled: boolean; managedTunnelName: string | null; hasPreviousIp: boolean; port: number };
        tunnelTokens: Option[];
        hasCloudflareTokens: boolean;
        dnsConflict: { hostname: string; current: string } | null;
        tokenCreate: { url: string; teamId: number | null; cloudflareTemplateUrls: { dns: string; tunnel: string } };
        urls: Record<'manual' | 'disable' | 'update' | 'automated' | 'api' | 'replaceDns' | 'integrationTokens', string>;
    } = $props();

    // svelte-ignore state_referenced_locally
    let dnsConflict = $state(initialConflict);
    let tokenId = $state<number | null>(null);
    let apiSshDomain = $state('');
    let cloudflareToken = $state('');
    let sshDomain = $state('');
    let errors = $state<Record<string, string>>({});
    let settingUp = $state(false);
    let configuring = $state(false);
    let updating = $state(false);
    let tokenDialogOpen = $state(false);
    let setupLogsOpen = $state(false);
    let updateLogsOpen = $state(false);
    let activityUrl = $state<string | null>(null);

    // Livewire: CloudflareTunnelConfigured => refresh().
    onTeamEvent('CloudflareTunnelConfigured', ['tunnel']);

    const disableActions = $derived([
        'Cloudflare Tunnel will be disabled for this server.',
        ...(tunnel.managedTunnelName ? ['The Cloudflare tunnel and the DNS record that Coolify created will be deleted.'] : []),
        ...(tunnel.hasPreviousIp
            ? ['The server IP address will be restored to its previous value.']
            : ['You must manually restore the direct server IP address.', 'The server may become inaccessible until the IP is corrected.']),
    ]);

    function showActivity(activityId: unknown): void {
        activityUrl = typeof activityId === 'number' ? `${serverLayout.urls.activity}/${activityId}` : null;
    }

    async function reloadingAction(url: string): Promise<true> {
        const answer = await postAction(url);
        if (succeeded(answer)) {
            router.reload({ only: ['tunnel', 'serverLayout'] });
        }
        return true;
    }

    /** wire:click="manualCloudflareConfig" of the link in the "Validate the server" callout. */
    function markManual(): void {
        reloadingAction(urls.manual);
    }

    async function updateTunnel(): Promise<void> {
        updating = true;
        const answer = await postAction<{ activityId?: number }>(urls.update);
        updating = false;
        if (answer?.activityId !== undefined) {
            showActivity(answer.activityId);
            updateLogsOpen = true;
        }
    }

    /** wire:submit="apiCloudflareConfig". */
    async function setUpWithApi(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        settingUp = true;
        const answer = await postAction<{ api_ssh_domain?: string; activityId?: number; dnsConflict?: { hostname: string; current: string } | null }>(urls.api, {
            cloudflare_integration_token_id: tokenId,
            api_ssh_domain: apiSshDomain,
        });
        settingUp = false;
        if (!answer) {
            return;
        }
        if (answer.api_ssh_domain !== undefined) {
            apiSshDomain = answer.api_ssh_domain;
        }
        errors = answer.errors ?? {};
        if (answer.dnsConflict !== undefined) {
            dnsConflict = answer.dnsConflict;
        }
        if (answer.activityId !== undefined) {
            // dispatch('automated') opens the logs dialog.
            showActivity(answer.activityId);
            setupLogsOpen = true;
        }
    }

    async function replaceDns(): Promise<true> {
        const answer = await postAction<{ activityId?: number; dnsConflict?: { hostname: string; current: string } | null }>(urls.replaceDns);
        if (answer?.dnsConflict !== undefined) {
            dnsConflict = answer.dnsConflict;
        }
        if (answer?.activityId !== undefined) {
            showActivity(answer.activityId);
            setupLogsOpen = true;
        }
        return true;
    }

    /** The existing-tunnel form: the logs dialog opens first (window `automated`), then automatedCloudflareConfig(). */
    async function configureWithTunnelToken(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        activityUrl = null;
        setupLogsOpen = true;
        configuring = true;
        const answer = await postAction<{ activityId?: number; ssh_domain?: string }>(urls.automated, { cloudflare_token: cloudflareToken, ssh_domain: sshDomain });
        configuring = false;
        if (answer?.ssh_domain !== undefined) {
            sshDomain = answer.ssh_domain;
        }
        errors = answer?.errors ?? {};
        if (answer?.activityId !== undefined) {
            showActivity(answer.activityId);
        }
    }

    /** integrationTokenAdded => selectAddedToken(): the only tunnel token is selected. */
    function tokenAdded(): void {
        tokenDialogOpen = false;
        router.reload({
            only: ['tunnelTokens', 'hasCloudflareTokens'],
            onSuccess: () => {
                if (tokenId === null && tunnelTokens.length === 1) {
                    tokenId = tunnelTokens[0].value;
                }
            },
        });
    }
</script>

<ServerLayout {serverLayout} activeMenu="cloudflare-tunnel">
    <div class="application-settings-form flex w-full flex-col gap-6">
        <SettingsSection id="server-cloudflare-overview-section" title="Cloudflare Tunnel"
            helper="Proxy SSH traffic through Cloudflare so the server SSH port can remain closed.">
            {#snippet actions()}
                {#if tunnel.enabled && canUpdate}
                    <Button loading={updating} onclick={updateTunnel}>Update Cloudflare Tunnel</Button>
                    <ProcessDialog title="Cloudflare Tunnel Update Logs" closeWithX size="xl" bind:open={updateLogsOpen}>
                        {#snippet content()}
                            <ActivityLog url={activityUrl} fullHeight />
                        {/snippet}
                    </ProcessDialog>
                {/if}
                {#if !tunnel.enabled}
                    <a class="button" href="https://coolify.io/docs/knowledge-base/cloudflare/tunnels/server-ssh" target="_blank">
                        Documentation
                        <ExternalLink />
                    </a>
                {/if}
                {#if !tunnel.enabled && isFunctional && canUpdate}
                    <ModalConfirmation title="Confirm manual Cloudflare Tunnel configuration" buttonTitle="I configured the tunnel manually"
                        actions={['Cloudflare and cloudflared have already been configured.', 'An incomplete setup can make the server unreachable.']}
                        confirmationText="I manually configured Cloudflare Tunnel" confirmationLabel="Type the confirmation text to continue."
                        shortConfirmationLabel="Confirmation text" onsubmit={() => reloadingAction(urls.manual)} />
                {/if}
                {#if tunnel.enabled}
                    <StatusBadge status="Enabled" type="success" />
                {/if}
            {/snippet}

            {#if tunnel.enabled}
                {#if tunnel.managedTunnelName}
                    <p class="mb-4 text-sm leading-6 text-neutral-600 dark:text-fg-dim">
                        Coolify manages this tunnel through the Cloudflare API (tunnel
                        <code>{tunnel.managedTunnelName}</code>).
                    </p>
                {/if}
                <Callout type="warning" title="Disabling the tunnel can interrupt server access">
                    The server IP must be restored to its direct address after disabling the tunnel.
                </Callout>
                {#if canUpdate}
                    <div class="mt-4">
                        <ModalConfirmation title="Disable Cloudflare Tunnel?" buttonTitle="Disable Cloudflare Tunnel" isErrorButton
                            actions={disableActions} confirmationText="DISABLE CLOUDFLARE TUNNEL"
                            confirmationLabel="Type the confirmation text to disable Cloudflare Tunnel." shortConfirmationLabel="Confirmation text"
                            onsubmit={() => reloadingAction(urls.disable)} />
                    </div>
                {/if}
            {:else if !isFunctional}
                <Callout type="info" title="Validate the server for automated setup">
                    Automated configuration requires a validated server, a Cloudflare token, and an SSH domain.
                    You can also
                    <button type="button" onclick={markManual} class="font-medium underline">
                        mark a manual configuration as complete
                    </button>.
                </Callout>
            {:else if !canUpdate}
                <Callout type="danger" title="Insufficient permissions">
                    You do not have permission to configure Cloudflare Tunnel for this server.
                </Callout>
            {:else}
                <ProcessDialog title="Cloudflare Tunnel Configuration Logs" closeWithX size="xl" bind:open={setupLogsOpen}>
                    {#snippet content()}
                        <ActivityLog url={activityUrl} fullHeight />
                    {/snippet}
                </ProcessDialog>

                {#if tunnelTokens.length === 0}
                    <Callout type="info" title="No Cloudflare token can manage tunnels">
                        {#if hasCloudflareTokens}
                            Enable the Cloudflare Tunnel capability on a Cloudflare token
                        {:else}
                            Add a Cloudflare token with the DNS and Cloudflare Tunnel capabilities
                        {/if}
                        in
                        <AppLink href={urls.integrationTokens} class="font-medium underline">Integration tokens</AppLink>.
                        The token needs Account - Cloudflare Tunnel - Edit, Zone - DNS - Edit, and Zone - Zone - Read.
                    </Callout>
                    {#if canCreateToken}
                        <div class="mt-4">
                            <ModalInput title="New Integration Token" bind:open={tokenDialogOpen}>
                                {#snippet content()}
                                    <button type="button" class="button button-highlighted">
                                        <Reicon name="plus" class="size-3.5" />
                                        Add Cloudflare token
                                    </button>
                                {/snippet}
                                <IntegrationTokenCreateForm url={tokenCreate.url} teamId={tokenCreate.teamId}
                                    cloudflareTemplateUrls={tokenCreate.cloudflareTemplateUrls} capabilities={['dns', 'tunnel']} onadded={tokenAdded} />
                            </ModalInput>
                        </div>
                    {/if}
                {:else}
                    <form onsubmit={setUpWithApi}>
                        <div class="grid gap-4 lg:grid-cols-2">
                            <Listbox id="cloudflare_integration_token_id" label="Cloudflare token" required placeholder="Select a token"
                                options={tunnelTokens} bind:value={() => tokenId ?? '', (value) => (tokenId = value === '' || value === null ? null : Number(value))}
                                error={errors.cloudflare_integration_token_id} />
                            <Input id="api_ssh_domain" label="SSH hostname" required placeholder="ssh.example.com"
                                helper="A hostname in a zone of the selected token. Cloudflare routes it to SSH port {tunnel.port} of this server."
                                bind:value={apiSshDomain} error={errors.api_ssh_domain} />
                        </div>
                        <div class="mt-4 flex justify-end">
                            <Button type="submit" isHighlighted loading={settingUp}>Set up tunnel</Button>
                        </div>
                    </form>
                    {#if dnsConflict}
                        <div class="mt-4">
                            <Callout type="warning" title="A DNS record already exists">
                                {dnsConflict.hostname} already points to {dnsConflict.current}.
                                Replace it with the tunnel record to continue.
                            </Callout>
                            <div class="mt-4">
                                <ModalConfirmation title="Replace DNS record?" buttonTitle="Replace DNS record"
                                    actions={[
                                        `The DNS record of ${dnsConflict.hostname} will point to the Cloudflare tunnel.`,
                                        'Traffic that uses the current record value will stop.',
                                    ]}
                                    confirmWithText={false} confirmWithPassword={false} onsubmit={replaceDns} />
                            </div>
                        </div>
                    {/if}
                {/if}

                <div class="mt-4 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                    <Collapsible title="Use an existing tunnel with its tunnel token">
                        <p class="text-sm leading-6 text-neutral-600 dark:text-fg-dim">
                            For a tunnel you created in the Cloudflare dashboard. Coolify does not need a
                            Cloudflare API token for this.
                        </p>
                        <form class="mt-4" onsubmit={configureWithTunnelToken}>
                            <div class="grid gap-4 lg:grid-cols-2">
                                <Input id="cloudflare_token" required label="Tunnel token" type="password"
                                    helper="The token of the tunnel connector, from the Cloudflare dashboard."
                                    bind:value={cloudflareToken} error={errors.cloudflare_token} />
                                <Input id="ssh_domain" label="SSH domain" required
                                    helper="The public hostname of the tunnel that routes to SSH on this server, without a protocol."
                                    bind:value={sshDomain} error={errors.ssh_domain} />
                            </div>
                            <div class="mt-4 flex justify-end">
                                <Button type="submit" loading={configuring}>Configure tunnel</Button>
                            </div>
                        </form>
                    </Collapsible>
                </div>
            {/if}
        </SettingsSection>
    </div>
</ServerLayout>
