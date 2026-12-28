import { router } from '@inertiajs/svelte';
import type { ConfirmationPayload } from '@/lib/confirmation';
import { sendJson, showAnswer } from '@/lib/http';
import { showAnswerToasts, type FlashToast } from '@/lib/toast';

/** The JSON answer of a Keys & Tokens action endpoint (Web\Security\*Controller). */
export type SecurityActionBody = {
    toast?: FlashToast;
    redirect?: string;
    [key: string]: unknown;
};

/**
 * Posts a Keys & Tokens action as JSON (with the confirmation payload of ModalConfirmation, when given), shows its
 * toast, and visits its `redirect`. Returns the body, or throws after an error toast (ModalConfirmation then opens
 * again on the same step).
 */
export async function postAction(url: string, data: Record<string, unknown> = {}, payload?: ConfirmationPayload): Promise<SecurityActionBody> {
    const answer = await sendJson<SecurityActionBody>(url, {
        method: 'POST',
        data: payload ? { ...data, password: payload.password, selectedActions: payload.selectedActions } : data,
    });
    if (!answer.ok) {
        showAnswer(answer);
        throw new Error(`Request failed with status ${answer.status}.`);
    }
    const body = answer.body ?? {};
    showAnswerToasts(body);
    if (body.redirect) {
        router.visit(body.redirect);
    }

    return body;
}
