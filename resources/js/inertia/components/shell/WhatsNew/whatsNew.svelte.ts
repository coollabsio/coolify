/**
 * The What's new modal of the account menu (Livewire: App\Livewire\SettingsDropdown, trigger="account-menu").
 * Data and actions go through Web\WhatsNewController. The unread count of the first paint is the shared
 * `changelogUnreadCount` prop (HandleInertiaRequests); a mark action sets the count that its response returns.
 */
import { page } from '@inertiajs/svelte';
import { requestJson, submitJson } from '@/lib/http';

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

export async function loadWhatsNew(): Promise<WhatsNewData | null> {
    const data = await requestJson<WhatsNewData>('/shell/whats-new');
    if (data) {
        setUnreadCount(data.unreadCount);
    }

    return data;
}

async function markRead(url: string, data: Record<string, unknown> = {}): Promise<void> {
    // Offline: the entry stays marked on this page, as with a failed Livewire call.
    const body = await requestJson<{ unreadCount: number }>(url, { method: 'POST', data, quiet: true });
    if (body) {
        setUnreadCount(body.unreadCount);
    }
}

export const markAsRead = (identifier: string): Promise<void> => markRead('/shell/whats-new/read', { identifier });

export const markAllAsRead = (): Promise<void> => markRead('/shell/whats-new/read-all');

/** Development instances only (Livewire: manualFetchChangelog). */
export const fetchLatest = (): Promise<unknown> => submitJson('/shell/whats-new/fetch');
