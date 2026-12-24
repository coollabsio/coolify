import { sectionRequest } from '@/components/resource/section';

/**
 * Runs an action of a Node page (NodePage::answer(): toasts and `succeeded`) and reloads the props in `reload`, also
 * after an error toast, like the render of the Livewire component. `errors` holds the 422 messages by field.
 */
export async function nodeAction(url: string, data: Record<string, unknown> = {}, reload: string[] = []): Promise<{ succeeded: boolean; errors: Record<string, string>; redirect?: string }> {
    const { ok, errors, body } = await sectionRequest<{ succeeded?: boolean; redirect?: string }>(url, data, { reload });

    return { succeeded: ok && body?.succeeded === true, errors, redirect: body?.redirect };
}

/** The URL of an action from a route with the placeholder `__action__`. */
export function actionPath(actionUrl: string, action: string): string {
    return actionUrl.replace('__action__', action);
}
