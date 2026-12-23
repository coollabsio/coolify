import { connectionState, getEcho } from '@/lib/echo';

/** While the realtime connection works, a refresh still runs this often, for an event that got lost. */
const SAFETY_INTERVAL_MS = 60_000;

type Cleanup = () => void;

/**
 * A poll that uses the realtime connection first. While Reverb is connected, `refresh` runs on the events that
 * `listen` subscribes (each event calls the refresh it gets), and every 60 s as a safety net. While Reverb is not
 * connected (no connection, connecting, unavailable, failed), `refresh` runs every `interval` ms, like the
 * Livewire wire:poll it replaces. After a reconnect it runs once, for the events that were missed. A hidden tab
 * skips the timer. While `keepPolling` returns true (for example while a row shows a running time), the timer
 * runs `refresh` every `interval` ms also while connected. Returns the cleanup; use it in an $effect.
 */
export function livePoll(options: {
    refresh: () => unknown;
    interval: number;
    listen?: (refresh: () => void) => Cleanup[];
    keepPolling?: () => boolean;
}): Cleanup {
    let lastRefresh = Date.now();
    const refresh = () => {
        lastRefresh = Date.now();
        void options.refresh();
    };

    const timer = setInterval(() => {
        if (document.visibilityState !== 'visible') {
            return;
        }
        const live = connectionState() === 'connected';
        if (!live || options.keepPolling?.() || Date.now() - lastRefresh >= SAFETY_INTERVAL_MS) {
            refresh();
        }
    }, options.interval);

    const stops = options.listen?.(refresh) ?? [];

    const connection = getEcho()?.connector.pusher.connection;
    let wasConnected = connectionState() === 'connected';
    const onStateChange = ({ current }: { current: string }) => {
        const connected = current === 'connected';
        if (connected && !wasConnected) {
            refresh();
        }
        wasConnected = connected;
    };
    connection?.bind('state_change', onStateChange);

    return () => {
        clearInterval(timer);
        for (const stop of stops) {
            stop();
        }
        connection?.unbind('state_change', onStateChange);
    };
}
