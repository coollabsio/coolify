import { router } from '@inertiajs/svelte';
import { toast, type ToastType } from '@/lib/toast';

/**
 * The props that pages/Resource/Configuration.svelte passes to every section component
 * (resources/js/inertia/components/resource/sections/*.svelte), besides `sectionProps`.
 * Server side: ResourceConfigurationController::resourceProp().
 */
export type SectionResource = {
    type: 'application' | 'database' | 'service' | 'cluster-application' | 'cluster-stack';
    uuid: string;
    name: string;
    teamId: number | null;
    routeParameters: Record<string, string>;
    /** Gate::allows('update' | 'deploy', $resource). */
    canUpdate: boolean;
    canDeploy: boolean;
};

/**
 * `refresh` of pages/Resource/Configuration.svelte (cluster types only): gets the section props and the heading status again,
 * now instead of with the next poll. `query` ("?page=2") is the view state of the section, for example a search: props() reads
 * it from the request, and the polls keep it. `pathname` opens another page that the same section class renders, without a
 * visit; the URL changes when the answer arrives. Answers false when it failed or a newer request replaced it.
 */
export type SectionRefresh = (target?: { pathname?: string; query?: string }) => Promise<boolean>;

/**
 * The props to reload after a change that Livewire answers with `configurationChanged` (persistent storage, environment
 * variables): the section and `layout`, whose `live.checker` carries the configuration checker (pending changes,
 * missing required variables).
 */
export const configurationChangedReload = ['sectionProps', 'layout'];

/** A toast of a section endpoint (App\Http\Controllers\Web\Resource\SectionResponse). */
export type SectionToast = { type: ToastType; title: string; description?: string };

export type SectionResult<T = Record<string, unknown>> = {
    ok: boolean;
    /** The 422 validation errors, by field (the first message of each). */
    errors: Record<string, string>;
    body: (T & { toasts?: SectionToast[] }) | null;
};

/**
 * Sends a section mutation (SectionRoutes) as JSON, shows the toasts of the answer, and reloads the props in `reload`
 * (Inertia partial reload; default ['sectionProps']; [] = no reload). A 422 answer returns the errors by field and shows
 * no toast (the form shows them under the fields), any other error shows an error toast.
 */
export async function sectionRequest<T = Record<string, unknown>>(
    url: string,
    data: Record<string, unknown> = {},
    { method = 'POST', reload = ['sectionProps'] }: { method?: 'POST' | 'PATCH' | 'PUT' | 'DELETE'; reload?: string[] } = {},
): Promise<SectionResult<T>> {
    let response: Response;
    try {
        response = await fetch(url, {
            method,
            credentials: 'same-origin',
            headers: {
                Accept: 'application/json',
                'Content-Type': 'application/json',
                'X-Requested-With': 'XMLHttpRequest',
                'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
            },
            body: JSON.stringify(data),
        });
    } catch {
        toast('error', 'Error', 'Something went wrong.');
        return { ok: false, errors: {}, body: null };
    }

    const body = (await response.json().catch(() => null)) as (T & { toasts?: SectionToast[]; message?: string; errors?: Record<string, string[]> }) | null;
    if (response.status === 422 && body?.errors) {
        const errors = Object.fromEntries(Object.entries(body.errors).map(([field, messages]) => [field, messages[0] ?? '']));
        return { ok: false, errors, body };
    }
    if (!response.ok) {
        toast('error', 'Error', body?.message || 'Something went wrong.');
        return { ok: false, errors: {}, body };
    }

    for (const item of body?.toasts ?? []) {
        toast(item.type, item.title, item.description ?? '');
    }
    if (reload.length) {
        router.reload({ only: reload });
    }

    return { ok: true, errors: {}, body };
}
