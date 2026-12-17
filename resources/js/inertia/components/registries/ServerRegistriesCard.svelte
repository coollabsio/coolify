<script lang="ts">
    // livewire/server/docker-registries/server-registries.blade.php (Livewire\Server\DockerRegistries\ServerRegistries,
    // lazy): the registry logins of one server. The rows load after the page (the Livewire placeholder shows meanwhile)
    // from DockerRegistriesController::rows(), which reads the Docker config over SSH.
    import { requestJson } from '@/components/server/api';
    import AppLink from '@/components/ui/AppLink.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import Skeleton from '@/components/ui/Skeleton.svelte';
    import SkeletonList from '@/components/ui/skeleton/List.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { toast, type ToastType } from '@/lib/toast';
    import LoginForm from './LoginForm.svelte';
    import { REGISTRY_LOGINS_CHANGED, type RegistryProvider, type RegistryRow, type RegistryServer, type RegistryUser } from './types';

    let { server, providers }: { server: RegistryServer; providers: RegistryProvider[] } = $props();

    type JsonToast = { type: ToastType; title: string; description?: string };

    let loaded = $state(false);
    let loading = $state(false);
    let registries = $state<RegistryRow[]>([]);
    let error = $state<string | null>(null);
    let loginChecks = $state<Record<string, { ok: boolean; message: string }>>({});
    let testing = $state(false);
    let showUsers = $state<Record<string, boolean>>({});
    let newOpen = $state(false);
    let loginOpen = $state<Record<string, boolean>>({});
    let editOpen = $state<Record<string, boolean>>({});

    // Public Docker Hub images need no login, so an unused Docker Hub row would only add noise.
    const dockerHubRow = $derived(registries.find((row) => row.registry === 'docker.io' && !row.logged_in) ?? null);
    const visibleRows = $derived(registries.filter((row) => row !== dockerHubRow));

    async function loadRegistries(): Promise<void> {
        loading = true;
        const body = await requestJson<{ registries: RegistryRow[]; error: string | null }>(server.urls.rows);
        loading = false;
        if (body) {
            registries = body.registries;
            error = body.error;
            loginChecks = {};
            loaded = true;
        }
    }

    $effect(() => {
        void loadRegistries();
        const refresh = (event: Event) => {
            if ((event as CustomEvent<{ servers: string[] }>).detail?.servers?.includes(server.uuid)) {
                void loadRegistries();
            }
        };
        window.addEventListener(REGISTRY_LOGINS_CHANGED, refresh);

        return () => window.removeEventListener(REGISTRY_LOGINS_CHANGED, refresh);
    });

    function showToast(item: JsonToast | undefined): void {
        if (item) {
            toast(item.type, item.title, item.description ?? '');
        }
    }

    async function testLogin(registry: string): Promise<void> {
        testing = true;
        const body = await requestJson<{ registry: string; check: { ok: boolean; message: string } | null; toast?: JsonToast }>(server.urls.test, {
            method: 'POST',
            data: { registry },
        });
        testing = false;
        if (body?.check) {
            loginChecks = { ...loginChecks, [body.registry]: body.check };
        }
        showToast(body?.toast);
    }

    async function logout(registry: string): Promise<true> {
        const body = await requestJson<{ toast?: JsonToast }>(server.urls.logout, { method: 'POST', data: { registry } });
        showToast(body?.toast);
        if (body?.toast?.type === 'success') {
            await loadRegistries();
        }
        return true;
    }

    function plural(word: string, count: number): string {
        return count === 1 ? word : `${word}s`;
    }

    function usedBySummary(users: RegistryUser[]): string {
        const counts = new Map<string, number>();
        users.forEach((user) => counts.set(user.type, (counts.get(user.type) ?? 0) + 1));
        return [...counts].map(([type, count]) => `${count} ${plural(type.toLowerCase(), count)}`).join(' · ');
    }

    function groupByType(users: RegistryUser[]): [string, RegistryUser[]][] {
        const groups = new Map<string, RegistryUser[]>();
        users.forEach((user) => groups.set(user.type, [...(groups.get(user.type) ?? []), user]));
        return [...groups];
    }
</script>

{#snippet usedByItem(user: RegistryUser, withType: boolean)}
    <span class="inline-flex max-w-full min-w-0 items-baseline gap-1">
        {#if user.link}
            <AppLink href={user.link} class="truncate hover:underline">{user.name}</AppLink>
        {:else}
            <span class="truncate">{user.name}</span>
        {/if}
        {#if withType}
            <span class="shrink-0 text-[11px] text-neutral-400 dark:text-fg-faint">{user.type}</span>
        {/if}
    </span>
{/snippet}

{#if !loaded}
    <!-- server-registries-placeholder.blade.php -->
    <div class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
        <div aria-hidden="true"
            class="flex items-center gap-3 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 dark:border-white/[0.08] dark:bg-white/[0.05]">
            <Skeleton class="size-4 shrink-0 rounded" />
            <Skeleton class="h-3 w-32 rounded-full" />
            <div class="ml-auto flex shrink-0 items-center gap-2">
                <Skeleton class="h-8 w-20 rounded-lg" />
                <Skeleton class="h-8 w-16 rounded-lg" />
            </div>
        </div>
        <SkeletonList rows={2} label="Loading registries" />
    </div>
{:else}
    <div class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
        <div class="flex items-center gap-3 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 dark:border-white/[0.08] dark:bg-white/[0.05]">
            <Reicon name="servers" class="size-4 shrink-0 text-neutral-500 dark:text-fg-dim" />
            <AppLink href={server.href} class="min-w-0 truncate text-[13px] font-semibold text-black hover:underline dark:text-fg">
                {server.name}
            </AppLink>
            <div class="ml-auto flex shrink-0 items-center gap-2">
                <button type="button" onclick={loadRegistries} disabled={loading || testing} class="button w-fit">
                    <Reicon name="refresh" class="size-3.5" />
                    Refresh
                </button>
                {#if server.functional}
                    <ModalInput buttonTitle="New" title="Log in to a registry" subtitle="Runs docker login on {server.name}." bind:open={newOpen}>
                        <LoginForm url={server.urls.login} {providers} onsuccess={() => (newOpen = false)} />
                    </ModalInput>
                {/if}
            </div>
        </div>

        {#if error}
            <div class="px-4 py-3 text-[12px] text-red-700 dark:text-red-300">{error}</div>
        {/if}

        {#if visibleRows.length === 0}
            {#if !error}
                <div class="px-4 py-3 text-[12px] text-neutral-500 dark:text-fg-faint">
                    Not logged in to any registry, and no resource on this server uses a private registry host.
                </div>
            {/if}
        {:else}
            <div class="overflow-x-auto">
                <div
                    class="grid min-w-[760px] grid-cols-[minmax(0,1fr)_9rem_minmax(0,1fr)_4.5rem] border-b border-neutral-200 px-4 py-2 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                    <div>Registry</div>
                    <div>Status</div>
                    <div>Used by</div>
                    <div class="text-right">Actions</div>
                </div>
                {#each visibleRows as row (row.registry)}
                    {@const usedByCount = row.used_by.length}
                    {@const check = loginChecks[row.registry]}
                    <div class="min-w-[760px] border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                        <div class="grid min-h-11 grid-cols-[minmax(0,1fr)_9rem_minmax(0,1fr)_4.5rem] items-center px-4 py-2 text-[12px]">
                            <div class="truncate font-mono">{row.registry}</div>
                            <div>
                                {#if row.logged_in && check && !check.ok}
                                    <StatusBadge type="error" label="Login failed" title={check.message} />
                                {:else if row.logged_in}
                                    <StatusBadge type="success" label={row.source === 'credHelpers' ? 'Credential helper' : 'Logged in'} />
                                {:else if error}
                                    <StatusBadge label="Unknown" />
                                {:else}
                                    <StatusBadge type={row.registry === 'docker.io' ? 'neutral' : 'warning'} label="Not logged in"
                                        title={row.registry === 'docker.io' ? 'Public Docker Hub images do not need a login.' : undefined} />
                                {/if}
                            </div>
                            <div class="min-w-0 text-neutral-600 dark:text-fg-dim">
                                {#if usedByCount === 0}
                                    <span class="text-neutral-400 dark:text-fg-faint">-</span>
                                {:else if usedByCount === 1}
                                    {@render usedByItem(row.used_by[0], true)}
                                {:else}
                                    <button type="button" onclick={() => (showUsers = { ...showUsers, [row.registry]: !showUsers[row.registry] })}
                                        aria-expanded={!!showUsers[row.registry]}
                                        class="inline-flex max-w-full items-center gap-1 hover:text-black dark:hover:text-fg">
                                        <span class="truncate">{usedBySummary(row.used_by)}</span>
                                        <Reicon name="chevron-down" class={['size-3 shrink-0 transition-transform', showUsers[row.registry] && 'rotate-180']} />
                                    </button>
                                {/if}
                            </div>
                            <div class="flex justify-end">
                                {#if row.logged_in && row.source === 'auths'}
                                    <RowActions label="Registry actions">
                                        <RowAction onclick={() => testLogin(row.registry)} disabled={testing}>Test</RowAction>
                                        <ModalInput title="Edit login for {row.registry}"
                                            subtitle="Runs docker login on {server.name} again. The new values replace the old login."
                                            bind:open={() => !!editOpen[row.registry], (value) => (editOpen = { ...editOpen, [row.registry]: value })}>
                                            {#snippet content()}
                                                <RowAction>Edit</RowAction>
                                            {/snippet}
                                            <LoginForm url={server.urls.login} {providers} editRegistry={row.registry} currentUsername={row.username}
                                                registryProvider={row.provider} onsuccess={() => (editOpen = { ...editOpen, [row.registry]: false })} />
                                        </ModalInput>
                                        {#snippet danger()}
                                            <ModalConfirmation title="Delete the login for {row.registry}?" buttonFullWidth
                                                actions={[
                                                    `Runs docker logout on ${server.name} and removes the saved credentials.`,
                                                    'The server can no longer pull private images from this registry.',
                                                    'Deployments that need this registry fail until you log in again.',
                                                ]}
                                                confirmWithText={false} confirmWithPassword={false} onsubmit={() => logout(row.registry)}>
                                                {#snippet trigger()}
                                                    <RowAction>Delete</RowAction>
                                                {/snippet}
                                            </ModalConfirmation>
                                        {/snippet}
                                    </RowActions>
                                {:else if row.logged_in}
                                    <button type="button" onclick={() => testLogin(row.registry)} disabled={testing} class="button w-fit"
                                        title="Run docker login with the saved credentials">Test</button>
                                {:else if !error && server.functional}
                                    <ModalInput buttonTitle="Log in" title="Log in to {row.registry}" subtitle="Runs docker login on {server.name}."
                                        bind:open={() => !!loginOpen[row.registry], (value) => (loginOpen = { ...loginOpen, [row.registry]: value })}>
                                        <LoginForm url={server.urls.login} {providers} presetRegistry={row.registry} registryProvider={row.provider}
                                            onsuccess={() => (loginOpen = { ...loginOpen, [row.registry]: false })} />
                                    </ModalInput>
                                {/if}
                            </div>
                        </div>
                        {#if usedByCount > 1 && showUsers[row.registry]}
                            <div class="grid gap-x-6 gap-y-3 bg-neutral-50 px-4 py-3 text-[12px] sm:grid-cols-3 dark:bg-white/[0.02]">
                                {#each groupByType(row.used_by) as [type, users] (type)}
                                    <div class="min-w-0">
                                        <p class="mb-1 text-[11px] font-medium text-neutral-500 dark:text-fg-faint">
                                            {plural(type, 2)} ({users.length})
                                        </p>
                                        <ul class="flex flex-col gap-0.5 text-neutral-600 dark:text-fg-dim">
                                            {#each users as user, index (index)}
                                                <li class="truncate">{@render usedByItem(user, false)}</li>
                                            {/each}
                                        </ul>
                                    </div>
                                {/each}
                            </div>
                        {/if}
                    </div>
                {/each}
            </div>
        {/if}

        {#if dockerHubRow && !error}
            <div class="border-t border-neutral-200 px-4 py-2.5 text-[12px] text-neutral-500 dark:border-white/[0.07] dark:text-fg-faint">
                {dockerHubRow.used_by.length}
                {dockerHubRow.used_by.length === 1 ? 'resource on this server uses' : 'resources on this server use'}
                Docker Hub images. Public images need no login. Log in to Docker Hub for private images or higher pull limits.
            </div>
        {/if}
    </div>
{/if}
