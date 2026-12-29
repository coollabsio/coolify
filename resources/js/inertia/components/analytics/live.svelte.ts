import { onDestroy } from 'svelte';
import { livePoll } from '@/lib/livePoll';

/**
 * wire:poll.60s="loadData" while a LiveToggle is on; turning it on refreshes at once (updatedLive()).
 * Call it during component initialisation.
 */
export function liveRefresh(refresh: () => unknown) {
    let on = $state(false);
    let stop: (() => void) | null = null;
    onDestroy(() => stop?.());

    return {
        get on() { return on; },
        set on(value) { on = value; },
        set(value: boolean): void {
            on = value;
            stop?.();
            stop = null;
            if (value) {
                void refresh();
                stop = livePoll({ refresh, interval: 60_000, keepPolling: () => true });
            }
        },
    };
}
