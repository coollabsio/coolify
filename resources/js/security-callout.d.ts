/** Types of security-callout.js for the Svelte dashboard (resources/js/inertia/pages/Dashboard/Index.svelte). */
export function securityCallout(current: string[], stored: string | null): { visible: boolean; reset: boolean };

export function dismissSecurityCallout(current: string[], stored: string | null): string;
