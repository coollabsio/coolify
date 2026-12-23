/**
 * The What's new modal of the account menu (Livewire: App\Livewire\SettingsDropdown, trigger="account-menu").
 * Data and actions go through Web\WhatsNewController. The unread count of the first paint is the shared
 * `changelogUnreadCount` prop (HandleInertiaRequests); a mark action sets the count that its response returns.
 */
import { page } from '@inertiajs/svelte';

export type ChangelogEntry = {
    tag_name: string;
    title: string;
    content: string;
    content_html: string;
    published_at: string;
    is_read: boolean;
};

export type WhatsNewData = {
    entries: ChangelogEntry[];
    unreadCount: number;
    currentVersion: string;
    canFetch: boolean;
};

export type ResponseToast = { type: 'success' | 'error'; title: string; description: string };

const HEADERS = { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' };

/**
 * The count after a mark action. It holds while the prop still has the value it replaced: a partial reload
 * keeps the old shared prop, and a full visit brings a fresh count.
 */
let override = $state<{ replaces: number; count: number } | null>(null);

function sharedCount(): number {
    return Number((page.props as { changelogUnreadCount?: number }).changelogUnreadCount ?? 0);
}

export function unreadCount(): number {
    const shared = sharedCount();

    return override && override.replaces === shared ? override.count : shared;
}

function setUnreadCount(count: number): void {
    override = { replaces: sharedCount(), count };
}

function post(url: string, body: Record<string, unknown> = {}): Promise<Response> {
    const token = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '';

    return fetch(url, {
        method: 'POST',
        headers: { ...HEADERS, 'Content-Type': 'application/json', 'X-CSRF-TOKEN': token },
        body: JSON.stringify(body),
    });
}

export async function loadWhatsNew(): Promise<WhatsNewData | null> {
    try {
        const response = await fetch('/shell/whats-new', { headers: HEADERS });
        if (!response.ok) {
            return null;
        }
        const data = (await response.json()) as WhatsNewData;
        setUnreadCount(data.unreadCount);

        return data;
    } catch {
        return null;
    }
}

async function markRead(url: string, body: Record<string, unknown> = {}): Promise<void> {
    try {
        const response = await post(url, body);
        if (response.ok) {
            setUnreadCount(((await response.json()) as { unreadCount: number }).unreadCount);
        }
    } catch {
        // Offline: the entry stays marked on this page, as with a failed Livewire call.
    }
}

export const markAsRead = (identifier: string): Promise<void> => markRead('/shell/whats-new/read', { identifier });

export const markAllAsRead = (): Promise<void> => markRead('/shell/whats-new/read-all');

/** Development instances only (Livewire: manualFetchChangelog). */
export async function fetchLatest(): Promise<ResponseToast | null> {
    try {
        const response = await post('/shell/whats-new/fetch');
        if (response.status === 204) {
            return null;
        }

        return ((await response.json()) as { toast?: ResponseToast }).toast ?? null;
    } catch {
        return null;
    }
}
