import { onDestroy } from 'svelte';
import { sectionRequest } from '@/components/resource/section';
import { listenTeamEvent } from '@/components/server/api';
import { livePoll } from '@/lib/livePoll';
import { currentTeamId } from '@/lib/realtime';

/**
 * Refreshes a list of backup executions while `canRefresh` (the first page is shown): on BackupCreated of the team
 * channel, and every 5 seconds without Reverb (wire:poll.5000ms). A running execution has no event for its running
 * time or for a crashed job, so it keeps the 5 s poll. Returns whether the component is destroyed. Call it during
 * component initialisation.
 */
export function refreshExecutions({ canRefresh, refresh, statuses }: {
    canRefresh: () => boolean;
    refresh: () => Promise<void>;
    statuses: () => { status: string }[];
}): () => boolean {
    let destroyed = false;
    const teamId = currentTeamId();
    const stopPolling = livePoll({
        refresh: () => {
            if (canRefresh()) {
                void refresh();
            }
        },
        interval: 5000,
        listen: (onEvent) => [listenTeamEvent(teamId, 'BackupCreated', onEvent)],
        keepPolling: () => statuses().some((execution) => execution.status === 'running'),
    });
    onDestroy(() => {
        destroyed = true;
        stopPolling();
    });

    return () => destroyed;
}

/** The "clean failed backups" confirmation; an error keeps its dialog open. `reload` are the props to reload. */
export async function cleanupFailedBackups(url: string, load: () => Promise<void>, reload: string[] = []): Promise<true> {
    const result = await sectionRequest(url, {}, { reload });
    if (!result.ok) {
        throw new Error('The cleanup of the failed backups failed.');
    }
    await load();

    return true;
}
