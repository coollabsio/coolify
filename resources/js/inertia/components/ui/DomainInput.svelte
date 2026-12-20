<script lang="ts" module>
    export type DomainParts = { scheme: string; host: string; port: string | number | null; path: string };
</script>

<script lang="ts">
    // components/forms/domain-input.blade.php: protocol, host, port, and path of a URL.
    import FieldError from './FieldError.svelte';
    import Callout from './Callout.svelte';
    import Listbox from './Listbox.svelte';

    let {
        id,
        parts = $bindable(),
        error,
        hostLabel = 'Domain',
        hostPlaceholder = 'app.example.com',
        portPlaceholder = '3000',
        pathPlaceholder = '/api/v3',
        pathHelper = 'Optional path, query, or fragment appended after the domain and port.',
        inheritsPort = false,
        inheritedPort = null,
        hidePort = false,
        onchange,
    }: {
        id: string;
        parts: DomainParts;
        /** The error of the whole URL or of the host. */
        error?: string;
        hostLabel?: string;
        hostPlaceholder?: string;
        portPlaceholder?: string;
        pathPlaceholder?: string;
        pathHelper?: string;
        /**
         * Blade inheritedPortExpression: the port placeholder is the inherited port, and a "Port is required"
         * callout shows while there is neither an inherited port nor a port.
         */
        inheritsPort?: boolean;
        inheritedPort?: number | null;
        /** Blade hidePortExpression: the port comes from somewhere else (a service endpoint), so no Port field. */
        hidePort?: boolean;
        /** Called after any part changes. */
        onchange?: () => void;
    } = $props();
</script>

<div class="grid gap-4 {hidePort ? 'sm:grid-cols-[8rem_minmax(0,1fr)]' : 'sm:grid-cols-[8rem_minmax(0,1fr)_8rem]'}">
    <div class="min-w-0">
        <Listbox id="{id}-protocol" label="Protocol" portal bind:value={parts.scheme} {onchange} options={[
            { value: 'https', label: 'https' },
            { value: 'http', label: 'http' },
        ]} />
    </div>

    <div class="min-w-0">
        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
            <label for="{id}-host" class="mb-0! flex items-center gap-1.5 leading-4">
                {hostLabel} <span class="text-helper">*</span>
            </label>
        </div>
        <input id="{id}-host" type="text" class="input" bind:value={parts.host} {onchange}
            placeholder={hostPlaceholder} autocomplete="off" required />
        {#if error}
            <p class="mt-1 text-[12px] text-red-500"><FieldError message={error} /></p>
        {/if}
    </div>

    <div class="min-w-0" hidden={hidePort}>
        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
            <label for="{id}-port" class="mb-0! flex items-center gap-1.5 leading-4">Port</label>
        </div>
        <input id="{id}-port" type="number" class="input" bind:value={parts.port} {onchange}
            placeholder={inheritsPort ? String(inheritedPort ?? '') : portPlaceholder} min="1" max="65535" inputmode="numeric" />
    </div>

    {#if inheritsPort && !inheritedPort && !parts.port}
        <div class="min-w-0 sm:col-span-full">
            <Callout type="danger" title="Port is required">
                The proxy cannot route this domain. Enter the port your container listens on in the Port field.
            </Callout>
        </div>
    {/if}

    <div class="min-w-0 sm:col-span-full">
        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
            <label for="{id}-path" class="mb-0! flex items-center gap-1.5 leading-4">Path</label>
        </div>
        <input id="{id}-path" type="text" class="input" bind:value={parts.path} {onchange}
            placeholder={pathPlaceholder} autocomplete="off" />
        <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">
            {pathHelper}
        </p>
    </div>
</div>
