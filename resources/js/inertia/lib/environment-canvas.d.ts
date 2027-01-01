// Types of resources/js/environment-canvas.js for the Svelte pages that use the canvas status rule.
declare module '*/environment-canvas.js' {
    export type StatusTone = 'ok' | 'warn' | 'bad' | 'idle' | 'busy';

    export const TONE_DOT: Record<StatusTone, string>;
    export function statusTone(status: string | null | undefined): StatusTone;
    export function statusLabel(status: string | null | undefined): string;
}
