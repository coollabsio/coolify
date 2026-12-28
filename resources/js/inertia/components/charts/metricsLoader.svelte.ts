import { untrack } from 'svelte';
import { requestJson } from '@/lib/http';

/** layouts/base.blade.php cpuColor and ramColor. */
export const cpuColor = '#1e90ff';
export const ramColor = '#00ced1';

export const intervalOptions = [
    { value: 5, label: 'Last 5 minutes' },
    { value: 10, label: 'Last 10 minutes' },
    { value: 30, label: 'Last 30 minutes' },
    { value: 60, label: 'Last hour' },
    { value: 720, label: 'Last 12 hours' },
    { value: 10080, label: 'Last week' },
    { value: 43200, label: 'Last 30 days' },
];

/**
 * The time range and the live refresh of the metrics of a server or a resource. The series load from `url` at once,
 * on a new time range, and every 5 s (ranges up to one hour) or 60 s while live refresh is on.
 * Call it during component initialisation.
 */
export function metricsLoader<T extends object>(enabled: () => boolean, url: (interval: number) => string, apply: (data: T) => void) {
    let interval = $state(5);
    let live = $state(true);
    /** Livewire pollSeconds(). */
    const pollSeconds = $derived(live ? (interval <= 60 ? 5 : 60) : null);

    /**
     * Livewire loadData(). The server reads once per refresh period (Livewire pollData()): a throttled poll keeps the
     * shown data, and a throttled first read or range change tries once more when the period ends.
     */
    async function load(retryWhenThrottled = true): Promise<void> {
        const requested = url(interval);
        const next = await requestJson<T | { throttled: true; retryAfter: number }>(requested, { quiet: !retryWhenThrottled });
        if (next && 'throttled' in next) {
            if (retryWhenThrottled) {
                setTimeout(() => requested === url(interval) && load(false), next.retryAfter * 1000);
            }
        } else if (next) {
            apply(next);
        }
    }

    // x-init="$wire.loadData()".
    $effect(() => {
        if (enabled()) {
            untrack(() => load());
        }
    });

    // wire:poll.{pollSeconds}s="pollData".
    $effect(() => {
        const seconds = pollSeconds;
        if (!enabled() || seconds === null) {
            return;
        }
        const timer = setInterval(() => {
            if (document.visibilityState === 'visible') {
                load(false);
            }
        }, seconds * 1000);

        return () => clearInterval(timer);
    });

    return {
        get interval() { return interval; },
        get live() { return live; },
        set live(value) { live = value; },
        load,
        /** Livewire updatedInterval() and setInterval(). */
        changeInterval(value: unknown): Promise<void> {
            interval = Number(value);
            live = interval <= 60;

            return load();
        },
        /** Livewire updatedLive(): turning live on refreshes at once. */
        onLiveChange(value: boolean): void {
            if (value) {
                void load();
            }
        },
    };
}
