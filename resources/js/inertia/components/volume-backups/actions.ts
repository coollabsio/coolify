import { sectionRequest } from '@/components/resource/section';
import { openPage } from '@/lib/shell.svelte';
import type { ScheduleProps } from './types';


/** VolumeBackups::toggleEnabled(). Resolves to whether it was saved. */
export async function toggleSchedule(schedule: ScheduleProps, reload: string[]): Promise<boolean> {
    return (await sectionRequest(schedule.urls.toggle, {}, { reload })).ok;
}

/** VolumeBackups::backupNow(): queues a run and opens the executions page. */
export async function backupNow(schedule: ScheduleProps): Promise<void> {
    const result = await sectionRequest<{ redirect?: string }>(schedule.urls.run, {}, { reload: [] });
    if (result.ok && result.body?.redirect) {
        openPage(result.body.redirect);
    }
}
