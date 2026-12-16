<script lang="ts">
    // livewire/server/destinations.blade.php (Livewire\Server\Destinations): the destinations of the server, "Scan
    // networks" (Docker networks that are no destination yet), and the "New Destination" dialog
    // (livewire/destination/new/docker.blade.php with this server chosen).
    import { router } from '@inertiajs/svelte';
    import CreateForm, { type CreateDestinationProps } from '@/components/destination/CreateForm.svelte';
    import { requestJson } from '@/components/server/api';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { toast } from '@/lib/toast';

    type Destination = { uuid: string; network: string; isSwarm: boolean; url: string };

    let { serverLayout, isSwarm, swarmDeprecation, isFunctional, canUpdate, destinations, create, urls }: {
        serverLayout: ServerLayoutData;
        isSwarm: boolean;
        swarmDeprecation: string | null;
        isFunctional: boolean;
        canUpdate: boolean;
        destinations: Destination[];
        create: CreateDestinationProps | null;
        urls: { scan: string; add: string };
    } = $props();

    // Livewire $networks: the result of the last scan. It stays after "Add destination", as on the Livewire page.
    let networks = $state<string[]>([]);
    let scanning = $state(false);
    let adding = $state<string | null>(null);

    async function scan(): Promise<void> {
        scanning = true;
        const result = await requestJson<{ type: 'success' | 'error'; message: string; networks: string[] }>(urls.scan, { method: 'POST' });
        scanning = false;
        if (!result) {
            return;
        }
        if (result.type === 'success') {
            networks = result.networks;
        }
        toast(result.type, result.type === 'success' ? 'Success' : 'Error', result.message);
    }

    function add(network: string): void {
        adding = network;
        router.post(urls.add, { network }, {
            preserveScroll: true,
            preserveState: true,
            onFinish: () => (adding = null),
        });
    }
</script>

<ServerLayout {serverLayout} activeMenu="destinations">
    <div class="application-settings-form flex w-full flex-col gap-6">
        {#if isSwarm}
            <Callout type="warning" title="Docker Swarm support is deprecated">
                {swarmDeprecation}
            </Callout>
        {/if}

        {#if isFunctional}
            <SettingsSection id="server-destinations-section" title="Destinations"
                helper="Docker networks used to isolate and connect resources on this server." flush>
                {#snippet actions()}
                    <div class="flex items-center gap-2">
                        <Button authDisabled={!canUpdate} disabled={!canUpdate} loading={scanning} onclick={scan}>
                            <Reicon name="refresh" class="size-3.5" />
                            Scan networks
                        </Button>
                        {#if create}
                            <ModalInput buttonTitle="+ Add" title="New Destination">
                                <CreateForm {create} />
                            </ModalInput>
                        {/if}
                    </div>
                {/snippet}

                {#each destinations as destination (destination.uuid)}
                    <AppLink href={destination.url}
                        class="flex items-center gap-4 border-b border-neutral-200 px-4 py-3 transition-colors last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.08] dark:hover:bg-white/[0.03]">
                        <div
                            class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                            <Reicon name="destinations" class="size-4" />
                        </div>
                        <div class="min-w-0 flex-1">
                            <p class="truncate text-sm font-medium text-neutral-950 dark:text-fg">
                                {destination.network}
                            </p>
                            <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">
                                {destination.isSwarm ? 'Docker Swarm' : 'Standalone Docker'}
                            </p>
                        </div>
                    </AppLink>
                {:else}
                    <Empty size="sm" title="No destinations"
                        description="Add a destination or scan the server for existing Docker networks."
                        iconName="destinations" />
                {/each}
            </SettingsSection>

            {#if networks.length > 0}
                <SettingsSection id="server-found-networks-section" title="Discovered networks"
                    helper="Networks found on the server that are not registered as Coolify destinations." flush>
                    {#each networks as network (network)}
                        <div
                            class="flex items-center justify-between gap-4 border-b border-neutral-200 px-4 py-3 last:border-b-0 dark:border-white/[0.08]">
                            <div>
                                <p class="text-sm font-medium text-neutral-950 dark:text-fg">
                                    {network}
                                </p>
                                <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">Docker network</p>
                            </div>
                            <Button authDisabled={!canUpdate} disabled={!canUpdate} loading={adding === network} onclick={() => add(network)}>
                                Add destination
                            </Button>
                        </div>
                    {/each}
                </SettingsSection>
            {/if}
        {:else}
            <SettingsSection title="Destinations" helper="Docker networks used to isolate and connect resources on this server.">
                <Empty size="sm" title="Server validation required"
                    description="Validate this server before managing its destinations."
                    iconName="destinations" />
            </SettingsSection>
        {/if}
    </div>
</ServerLayout>
