import { router } from '@inertiajs/svelte';
import { sectionRequest } from '@/components/resource/section';
import { isSveltePath, keepSvelteUi } from '@/lib/shell.svelte';
import type { ScheduleProps } from './types';

/** Opens a URL of an endpoint answer: an Inertia visit for a Svelte page, else a full page load. */
export function openRedirect(redirect: string): void {
    if (isSveltePath(new URL(redirect, window.location.href).pathname)) {
        router.visit(redirect);
    } else {
        window.location.href = keepSvelteUi(redirect);
    }
}

/** VolumeBackups::toggleEnabled(). Resolves to whether it was saved. */
export async function toggleSchedule(schedule: ScheduleProps, reload: string[]): Promise<boolean> {
    return (await sectionRequest(schedule.urls.toggle, {}, { reload })).ok;
}

/** VolumeBackups::backupNow(): queues a run and opens the executions page. */
export async function backupNow(schedule: ScheduleProps): Promise<void> {
    const result = await sectionRequest<{ redirect?: string }>(schedule.urls.run, {}, { reload: [] });
    if (result.ok && result.body?.redirect) {
        openRedirect(result.body.redirect);
    }
}
