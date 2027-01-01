import { router } from '@inertiajs/svelte';
import { submitJson, type SubmitResult } from '@/lib/http';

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

/**
 * Sends a section mutation (SectionRoutes) with submitJson() and reloads the props in `reload` (Inertia partial
 * reload; default ['sectionProps']; [] = no reload).
 */
export async function sectionRequest<T = Record<string, unknown>>(
    url: string,
    data: Record<string, unknown> = {},
    { method = 'POST', reload = ['sectionProps'] }: { method?: 'POST' | 'PATCH' | 'PUT' | 'DELETE'; reload?: string[] } = {},
): Promise<SubmitResult<T>> {
    const result = await submitJson<T>(url, data, { method });
    if (result.ok && reload.length) {
        router.reload({ only: reload });
    }

    return result;
}
