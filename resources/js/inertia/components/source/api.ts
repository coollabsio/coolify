import { sendJson, showAnswer } from '@/lib/http';
import { showAnswerToasts, type FlashToast } from '@/lib/toast';

/** The JSON answer of the source page actions (Web\Source\GithubAppController, Web\Source\GitOAuthSourceController). */
export type SourceAnswer = {
    toast?: FlashToast;
    /** Validation messages by field (GitHub save). */
    errors?: Record<string, string>;
    redirect?: string;
    [key: string]: unknown;
};

/**
 * Sends a source action and shows its toast, like the Livewire `success` / `error` / `info` events.
 * Returns the answer and whether the request succeeded (2xx), or null after a network error.
 */
export async function sendSourceAction(url: string, data: Record<string, unknown> = {}, method: 'POST' | 'DELETE' = 'POST'): Promise<{ ok: boolean; body: SourceAnswer } | null> {
    const answer = await sendJson<SourceAnswer>(url, { method, data });
    if (answer.body?.errors) {
        showAnswerToasts(answer.body);
    } else {
        showAnswer(answer);
    }

    return answer.status === 0 ? null : { ok: answer.ok, body: answer.body ?? {} };
}
