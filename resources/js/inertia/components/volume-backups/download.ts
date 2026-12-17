import { keepSvelteUi } from '@/lib/shell.svelte';
import { requestJson } from '@/components/server/api';
import { toast, type ToastType } from '@/lib/toast';

type DownloadAnswer = {
    url?: string;
    downloadId?: string;
    toasts?: { type: ToastType; title: string; description?: string }[];
};

/**
 * A backup download (PreparesBackupDownloads): without the instance download S3 storage the browser opens `direct`.
 * Else the endpoint answers the URL to open now, or the id of a download that the storage prepares; then
 * `statusUrl?id=` is polled every 3 seconds (checkDownloads()) until the link is ready or the job failed.
 */
export async function download({ direct, url, data, statusUrl, isDestroyed }: {
    direct: string | null;
    url: string;
    data: Record<string, unknown>;
    statusUrl: string;
    isDestroyed: () => boolean;
}): Promise<void> {
    if (direct) {
        window.open(direct, '_blank');
        return;
    }
    const body = await requestJson<DownloadAnswer>(url, { method: 'POST', data });
    for (const item of body?.toasts ?? []) {
        toast(item.type, item.title, item.description ?? '');
    }
    if (body?.url) {
        window.location.href = keepSvelteUi(body.url);
        return;
    }
    if (!body?.downloadId) {
        return;
    }
    while (!isDestroyed()) {
        await new Promise((resolve) => setTimeout(resolve, 3000));
        const status = await requestJson<{ status?: string; url?: string; message?: string }>(`${statusUrl}?id=${encodeURIComponent(body.downloadId)}`);
        if (status?.status === 'ready' && status.url) {
            window.location.href = keepSvelteUi(status.url);
            return;
        }
        if (status?.status === 'failed') {
            toast('error', 'Error', status.message ?? '');
            return;
        }
    }
}
