import { sendJson, showAnswer } from '@/lib/http';
import { showAnswerToasts, type FlashToast } from '@/lib/toast';

export type TeamResponse<T = Record<string, never>> = T & {
    toast?: FlashToast;
    redirect?: string;
    message?: string;
    errors?: Record<string, string[]>;
};

/**
 * Posts to an endpoint of the team pages (App\Http\Controllers\Web\Team\*), shows the `toast` of the answer, and
 * returns the status and the body. A failed request without a toast shows an error toast, except 422 field errors,
 * which the caller shows.
 */
export async function postTeam<T = Record<string, never>>(url: string, data: Record<string, unknown>): Promise<{ ok: boolean; status: number; body: TeamResponse<T> }> {
    const answer = await sendJson<TeamResponse<T>>(url, { method: 'POST', data });
    if (answer.status === 422) {
        showAnswerToasts(answer.body);
    } else {
        showAnswer(answer);
    }

    return { ok: answer.ok, status: answer.status, body: answer.body ?? ({} as TeamResponse<T>) };
}
