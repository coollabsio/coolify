<script lang="ts" module>
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';

    export type CreateDestinationProps = {
        url: string;
        /** A new random network name (new_public_id()). */
        network: string;
        servers: ListboxOption[];
        /** The chosen server (Livewire mount($server_id)); default: the first server. */
        serverId?: string;
    };

    /** Str::kebab() of Laravel: ucwords, remove whitespace, a dash before each capital, lower case. */
    function kebab(value: string): string {
        if (/^[a-z]+$/.test(value)) {
            return value;
        }
        const words = value.replace(/(^|[ \t\r\n\f\v])([a-z])/g, (_, before: string, letter: string) => before + letter.toUpperCase());

        return words.replace(/\s+/gu, '').replace(/(.)(?=[A-Z])/gu, '$1-').toLowerCase();
    }

    /** CreateDockerDestination::defaultName(). */
    export function defaultName(serverName: string, network: string): string {
        return kebab(`${serverName}-${network}`);
    }
</script>

<script lang="ts">
    // livewire/destination/new/docker.blade.php: the "New destination" form. DestinationController::store()
    // creates the destination and redirects to it. A failure is an error toast, and a validation error also
    // shows below its field, as on the Livewire form.
    import { useForm } from '@inertiajs/svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Input from '@/components/ui/Input.svelte';

    let { create }: { create: CreateDestinationProps } = $props();

    // svelte-ignore state_referenced_locally (the values at the time the page opened, as Livewire mount())
    const initialServer = create.servers.find((option) => String(option.value) === create.serverId) ?? create.servers[0];
    // svelte-ignore state_referenced_locally
    const initialNetwork = create.network;
    const initialName = defaultName(initialServer?.label ?? '', initialNetwork);

    const form = useForm({
        name: initialName,
        network: initialNetwork,
        serverId: String(initialServer?.value ?? ''),
    });

    // The values that Livewire last received, for wire:dirty.
    let synced = $state({ name: initialName, network: initialNetwork });

    function sync(): void {
        synced = { name: form.name, network: form.network };
    }

    // Livewire updatedServerId(): a new server gives a new default name from the current network.
    function serverChanged(value: string | number): void {
        const server = create.servers.find((option) => String(option.value) === String(value));
        form.name = defaultName(server?.label ?? '', form.network);
        sync();
    }

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        form.post(create.url, { preserveScroll: true, preserveState: true, onFinish: sync });
    }
</script>

<div class="w-full">
    <form class="flex w-full flex-col gap-4" onsubmit={submit}>
        <div class="grid gap-4 sm:grid-cols-2">
            <Input id="name" label="Name" required bind:value={form.name} dirty={form.name !== synced.name} error={form.errors.name} disabled={form.processing} />
            <Input id="network" label="Network" required bind:value={form.network} dirty={form.network !== synced.network} error={form.errors.network} disabled={form.processing} />
        </div>
        <Listbox id="serverId" label="Server" required options={create.servers} bind:value={form.serverId} onchange={serverChanged} error={form.errors.serverId} />
        <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.07]">
            <button class={['button button-highlighted', form.processing && 'is-loading']} type="submit" disabled={form.processing}>
                {#if form.processing}
                    <span class="inline-flex shrink-0 items-center gap-1.5">
                        <svg class="size-3.5 shrink-0 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                            <circle class="opacity-25" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="3" />
                            <path class="opacity-75" d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="3" stroke-linecap="round" />
                        </svg>
                    </span>
                {/if}
                Create destination
            </button>
        </div>
    </form>
</div>
