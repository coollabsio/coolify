<script lang="ts">
    // livewire/project/database/import.blade.php (Livewire Project\Database\Import): the restore of a backup into a
    // standalone database or a service database. `url` is the state endpoint of the database
    // (route('database.import.state', ['kind' => 'database'|'service-database', 'uuid' => ...]),
    // App\Http\Controllers\Web\Database\DatabaseImportController). The state loads on mount and again on the status
    // events that Import::getListeners() handles (DatabaseStatusChanged on the user channel, ServiceChecked).
    import { page } from '@inertiajs/svelte';
    import { onDestroy } from 'svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import { requestJson } from '@/components/server/api';
    import ImportForm from './ImportForm.svelte';
    import type { DatabaseImportState } from './types';
    import { getEcho } from '@/lib/echo';

    let { url }: { url: string } = $props();

    let state = $state<DatabaseImportState | null>(null);

    async function load(): Promise<void> {
        const body = await requestJson<DatabaseImportState>(url);
        if (body) {
            state = body;
        }
    }

    $effect(() => {
        void url;
        load();
    });

    const auth = (page.props.auth ?? {}) as { user?: { id: number } | null; team?: { id: number } | null };
    const echo = getEcho();
    if (echo) {
        const reload = () => load();
        const userChannel = auth.user ? echo.private(`user.${auth.user.id}`) : null;
        const teamChannel = auth.team ? echo.private(`team.${auth.team.id}`) : null;
        userChannel?.listen('.DatabaseStatusChanged', reload);
        teamChannel?.listen('.ServiceChecked', reload);
        onDestroy(() => {
            userChannel?.stopListening('.DatabaseStatusChanged', reload);
            teamChannel?.stopListening('.ServiceChecked', reload);
        });
    }
</script>

<div>
    {#if state === null}
        <div class="flex justify-center py-6"><Loading /></div>
    {:else if state.unsupported}
        <Empty title="Restore is not supported"
            description="This database type does not currently support backup imports."
            iconName="database" size="sm" />
    {:else if state.running && state.form}
        {#key url}
            <ImportForm form={state.form} />
        {/key}
    {:else}
        <Empty title="Start the database first"
            description="The database must be running before Coolify can restore a backup."
            iconName="database" size="sm" />
    {/if}
</div>
