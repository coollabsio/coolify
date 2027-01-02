import { keepSvelteUi } from '@/lib/shell.svelte';
import { requestJson, sendJson, showAnswer } from '@/lib/http';
import { toast, showAnswerToasts } from '@/lib/toast';

type DownloadAnswer = {
    url?: string;
    downloadId?: string;
};

/**
 * A backup download (PreparesBackupDownloads): without the instance download S3 storage the browser opens `direct`.
 * Else the endpoint answers the URL to open now, or the id of a download that the storage prepares.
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
    showAnswerToasts(body);
    if (body?.url) {
        window.location.href = keepSvelteUi(body.url);
        return;
    }
    if (body?.downloadId) {
        await waitForDownload(statusUrl, body.downloadId, isDestroyed);
    }
}

/**
 * Polls `statusUrl?id=` every 3 seconds (checkDownloads()) until the link of a prepared download is ready or the job
 * failed. A lost connection or a server error keeps the poll, a refused request ends it.
 */
async function waitForDownload(statusUrl: string, downloadId: string, isDestroyed: () => boolean): Promise<void> {
    while (!isDestroyed()) {
        await new Promise((resolve) => setTimeout(resolve, 3000));
        const answer = await sendJson<{ status?: string; url?: string; message?: string }>(`${statusUrl}?id=${encodeURIComponent(downloadId)}`);
        if (answer.status >= 400 && answer.status < 500) {
            showAnswer(answer);
            return;
        }
        if (answer.body?.status === 'ready' && answer.body.url) {
            window.location.href = keepSvelteUi(answer.body.url);
            return;
        }
        if (answer.body?.status === 'failed') {
            toast('error', 'Error', answer.body.message ?? '');
            return;
        }
    }
}
