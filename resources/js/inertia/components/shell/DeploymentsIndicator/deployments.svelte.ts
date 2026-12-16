/**
 * The active deployments of the session team (Web\ShellController::deployments()), shared by both copies of
 * the indicator (top bar and mobile top bar), so the page sends one request every 3 s, not one per copy.
 * Polls while at least one indicator is mounted and the tab is visible (Livewire: wire:poll.3000ms.visible),
 * and loads at once when the tab becomes visible again.
 */

export type ActiveDeployment = {
    applicationName: string | null;
    applicationUuid: string | null;
    url: string | null;
    status: 'in_progress' | 'queued';
    environmentPath: string;
    serverName: string | null;
    pullRequestId: number | null;
};

const URL = '/shell/deployments';
const INTERVAL_MS = 3000;

export const activeDeployments = $state<{ list: ActiveDeployment[] }>({ list: [] });

let subscribers = 0;
let timer: ReturnType<typeof setTimeout> | null = null;
let controller: AbortController | null = null;

async function load(): Promise<void> {
    controller?.abort();
    const current = new AbortController();
    controller = current;
    try {
        const response = await fetch(URL, {
            headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' },
            signal: current.signal,
        });
        if (response.ok) {
            const body = (await response.json()) as { deployments: ActiveDeployment[] };
            activeDeployments.list = body.deployments;
        }
    } catch {
        // Aborted or offline: keep the last list, as a failed Livewire poll does.
    } finally {
        if (controller === current) {
            controller = null;
            schedule();
        }
    }
}

function schedule(): void {
    if (timer !== null) {
        clearTimeout(timer);
        timer = null;
    }
    if (subscribers > 0 && !document.hidden) {
        timer = setTimeout(() => void load(), INTERVAL_MS);
    }
}

function stop(): void {
    if (timer !== null) {
        clearTimeout(timer);
        timer = null;
    }
    controller?.abort();
    controller = null;
}

function onVisibilityChange(): void {
    if (document.hidden) {
        stop();
    } else {
        void load();
    }
}

/** Starts polling for one indicator; returns the function that stops it (for onMount). */
export function subscribeToActiveDeployments(): () => void {
    subscribers++;
    if (subscribers === 1) {
        document.addEventListener('visibilitychange', onVisibilityChange);
        if (!document.hidden) {
            void load();
        }
    }

    return () => {
        subscribers--;
        if (subscribers === 0) {
            document.removeEventListener('visibilitychange', onVisibilityChange);
            stop();
        }
    };
}
