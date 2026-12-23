<script lang="ts">
    // livewire/server/registries.blade.php (Livewire\Server\Registries): the registry logins of this server.
    import ServerRegistriesCard from '@/components/registries/ServerRegistriesCard.svelte';
    import type { RegistryProvider, RegistryServer } from '@/components/registries/types';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';

    let { serverLayout, server, providers }: {
        serverLayout: ServerLayoutData;
        server: RegistryServer;
        providers: RegistryProvider[];
    } = $props();
</script>

<ServerLayout {serverLayout} activeMenu="registries">
    <div class="application-settings-form flex w-full flex-col gap-3">
        {#key server.uuid}
            <ServerRegistriesCard {server} {providers} />
        {/key}
        <p class="text-[12px] text-neutral-500 dark:text-fg-dim">
            Registry logins are read from the Docker config that deployments use. Use <b>Log in</b>, or run
            <code>docker login &lt;registry&gt;</code> on the server.
        </p>
    </div>
</ServerLayout>
