import { sendJson } from '@/lib/http';

/** RemembersCanvasView::saveListView(): a cookie that the next visit reads. */
export function saveListView(url: string, mode: 'table' | 'grid'): void {
    void sendJson(url, { method: 'POST', data: { view: mode }, keepalive: true });
}
