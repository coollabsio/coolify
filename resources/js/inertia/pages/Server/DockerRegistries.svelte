<script lang="ts">
    // livewire/server/docker-registries.blade.php (Livewire\Server\DockerRegistries): the registry logins of each
    // server that the user may update, and the multi-server login.
    import LoginForm from '@/components/registries/LoginForm.svelte';
    import ServerRegistriesCard from '@/components/registries/ServerRegistriesCard.svelte';
    import type { RegistryProvider, RegistryServer } from '@/components/registries/types';
    import Empty from '@/components/ui/Empty.svelte';
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';

    let { servers, serverOptions, providers, loginUrl }: {
        servers: RegistryServer[];
        serverOptions: ListboxOption[];
        providers: RegistryProvider[];
        loginUrl: string;
    } = $props();

    let loginOpen = $state(false);
</script>

<div class="w-full">
    <div class="mb-5 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div class="flex min-w-0 flex-col gap-1">
            <h1 class="min-w-0 text-[24px]! leading-7! font-semibold! tracking-tight!">Docker Registries</h1>
            <p class="text-[12px] text-neutral-500 dark:text-fg-dim">
                Registry logins on each server, read from the Docker config that deployments use. Use <b>Multi-server login</b>,
                or run <code>docker login &lt;registry&gt;</code> on a server.
            </p>
        </div>
        {#if servers.length > 0}
            <ModalInput buttonTitle="Multi-server login" title="Log in on multiple servers" isHighlightedButton
                subtitle="Runs docker login on each server that you choose." bind:open={loginOpen}>
                <LoginForm url={loginUrl} {providers} {serverOptions} onsuccess={() => (loginOpen = false)} />
            </ModalInput>
        {/if}
    </div>

    {#if servers.length === 0}
        <Empty title="No servers yet" description="Add a server to manage its Docker registry logins." iconName="servers" />
    {:else}
        <div class="flex flex-col gap-4">
            {#each servers as server (server.uuid)}
                <ServerRegistriesCard {server} {providers} />
            {/each}
        </div>
    {/if}
</div>
