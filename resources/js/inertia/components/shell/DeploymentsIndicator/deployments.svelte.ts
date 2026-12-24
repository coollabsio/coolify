import { listenTeamEvent } from '@/components/server/api';
import { livePoll } from '@/lib/livePoll';

/**
 * The active deployments of the session team (Web\ShellController::deployments()), shared by both copies of
 * the indicator (top bar and mobile top bar), so the page sends one request per refresh, not one per copy.
 * Refreshes on DeploymentQueueChanged of the team while at least one indicator is mounted, or every 3 s without
 * Reverb (Livewire: wire:poll.3000ms.visible), and loads at once when the tab becomes visible again.
 */

export type ActiveDeployment = {
    applicationName: string | null;
    applicationUuid: string | null;
    url: string | null;
    status: 'in_progress' | 'queued';
    serverName: string | null;
    pullRequestId: number | null;
};

const URL = '/shell/deployments';
const INTERVAL_MS = 3000;

export const activeDeployments = $state<{ list: ActiveDeployment[] }>({ list: [] });

let subscribers = 0;
let currentTeamId: number | undefined;
let stopPolling: (() => void) | null = null;
let controller: AbortController | null = null;
let loadAgain = false;

async function load(): Promise<void> {
    // Wait for a slow answer: a poll that cancels the open request would never show a list.
    if (controller) {
        loadAgain = true;
        return;
    }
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
            if (loadAgain) {
                loadAgain = false;
                void load();
            }
        }
    }
}

function start(teamId: number | undefined): void {
    stop();
    currentTeamId = teamId;
    document.addEventListener('visibilitychange', onVisibilityChange);
    stopPolling = livePoll({
        refresh: load,
        interval: INTERVAL_MS,
        listen: (refresh) => [listenTeamEvent(teamId, 'DeploymentQueueChanged', refresh)],
    });
    if (!document.hidden) {
        void load();
    }
}

function stop(): void {
    document.removeEventListener('visibilitychange', onVisibilityChange);
    stopPolling?.();
    stopPolling = null;
    loadAgain = false;
    controller?.abort();
    controller = null;
}

function onVisibilityChange(): void {
    if (!document.hidden) {
        void load();
    }
}

/**
 * Starts the refresh for one indicator of the team; returns the function that stops it (for an $effect). A
 * subscription for another team (after a team switch) moves the shared refresh to that team.
 */
export function subscribeToActiveDeployments(teamId: number | undefined): () => void {
    subscribers++;
    if (subscribers === 1 || teamId !== currentTeamId) {
        start(teamId);
    }

    return () => {
        subscribers--;
        if (subscribers === 0) {
            stop();
        }
    };
}
