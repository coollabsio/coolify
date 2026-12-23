import type { router } from '@inertiajs/svelte';

/** The statuses of a proxy in front of Coolify that could not reach it (502-504, 520-527, 530). */
export const INFRASTRUCTURE_FAILURE_STATUSES: Set<number>;

/** See livewire-request-failure.js. */
export function registerInertiaRequestFailureHandler(inertiaRouter: Pick<typeof router, 'on'>, documentObject?: Document, options?: { now?: () => number }): void;
