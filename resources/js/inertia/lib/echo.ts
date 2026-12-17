import Echo from 'laravel-echo';
import Pusher from 'pusher-js';

export type RealtimeEcho = Echo<'reverb'>;

let instance: RealtimeEcho | null = null;

/**
 * The Reverb connection of a signed-in Svelte page, created on first use. The options are those of the inline
 * Echo setup of layouts/base.blade.php on Livewire pages; the key, host, and port come from its
 * <meta name="coolify-realtime"> (config('constants.pusher.*') and getRealtime()). A signed-out page has no meta
 * tag and no connection (null), like the @auth setup.
 */
export function getEcho(): RealtimeEcho | null {
    if (instance) {
        return instance;
    }
    const meta = document.querySelector<HTMLMetaElement>('meta[name="coolify-realtime"]');
    if (!meta) {
        return null;
    }
    const port = meta.dataset.port ?? '';
    const options = {
        broadcaster: 'reverb',
        Pusher,
        key: meta.dataset.key || 'coolify',
        wsHost: meta.dataset.host || window.location.hostname,
        wsPort: port,
        wssPort: port,
        forceTLS: window.location.protocol === 'https:',
        encrypted: true,
        enableStats: false,
        enableLogging: true,
        disableStats: true,
        enabledTransports: ['ws', 'wss'],
        disabledTransports: ['sockjs', 'xhr_streaming', 'xhr_polling'],
        autoReconnect: true,
        reconnectionDelay: 1000,
        maxReconnectionDelay: 1000,
        reconnectionDelayGrowth: 1,
        maxAttempts: 15,
    };
    instance = new Echo(options as unknown as ConstructorParameters<typeof Echo<'reverb'>>[0]);

    return instance;
}

/** The Pusher connection state ('connected', 'connecting', ...) or null without a connection. */
export function connectionState(): string | null {
    return getEcho()?.connector.pusher.connection.state ?? null;
}
