// Types of the canvas modules in resources/js/canvas (JavaScript; the Livewire pages mount them too) that
// CanvasHost.svelte imports.
declare module '*/canvas/environment/EnvironmentCanvas.svelte' {
    import type { Component } from 'svelte';

    const EnvironmentCanvas: Component<{ container: HTMLElement; navigate?: (href: string) => void }>;
    export default EnvironmentCanvas;
}

declare module '*/canvas/deploy/DeployCanvas.svelte' {
    import type { Component } from 'svelte';

    const DeployCanvas: Component<Record<string, never>>;
    export default DeployCanvas;
}

declare module '*/canvas/deploy/state.svelte.js' {
    export function init(container: HTMLElement): void;
}

declare module '*/canvas/deploy/styles.js' {
    export function injectStyles(): void;
}
