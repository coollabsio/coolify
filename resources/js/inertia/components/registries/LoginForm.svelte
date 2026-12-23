<script lang="ts">
    // livewire/server/docker-registries/login.blade.php (Livewire\Server\DockerRegistries\Login): docker login on the
    // server of a card, or on the servers chosen on the overview page (serverOptions). The password is never sent back.
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { toast, type ToastType } from '@/lib/toast';
    import { untrack } from 'svelte';
    import { REGISTRY_LOGINS_CHANGED, type RegistryProvider } from './types';

    let {
        url,
        providers,
        serverOptions = null,
        editRegistry = null,
        currentUsername = null,
        presetRegistry = null,
        registryProvider = 'custom',
        onsuccess,
    }: {
        url: string;
        providers: RegistryProvider[];
        /** The overview page: the servers to choose (Login without a server). */
        serverOptions?: ListboxOption[] | null;
        editRegistry?: string | null;
        currentUsername?: string | null;
        presetRegistry?: string | null;
        /** Login::providerFor() of editRegistry or presetRegistry (the server knows the host patterns). */
        registryProvider?: string;
        /** Closes the modal (close-modal). */
        onsuccess?: () => void;
    } = $props();

    const uid = $props.id();

    function presetOf(value: string): RegistryProvider {
        return providers.find((provider) => provider.value === value) ?? providers.find((provider) => provider.value === 'custom')!;
    }

    // Login::mount()
    const initial = untrack(() => {
        if (editRegistry !== null) {
            return { provider: registryProvider, registry: editRegistry, username: currentUsername ?? '' };
        }
        if (presetRegistry !== null) {
            return { provider: registryProvider, registry: presetRegistry, username: presetOf(registryProvider).username };
        }
        return { provider: 'custom', registry: '', username: '' };
    });

    let provider = $state(initial.provider);
    let registry = $state(initial.registry);
    let username = $state(initial.username);
    let password = $state('');
    let selectedServers = $state<ListboxValue>([]);
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);

    const preset = $derived(presetOf(provider));
    const providerOptions = $derived<ListboxOption[]>(providers.map((item) => ({ value: item.value, label: item.label })));

    // Login::updatedProvider()
    function changeProvider(value: ListboxValue): void {
        provider = String(value);
        registry = editRegistry ?? presetOf(provider).registry;
        username = presetOf(provider).username;
        password = '';
    }

    async function login(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        saving = true;
        try {
            const response = await fetch(url, {
                method: 'POST',
                credentials: 'same-origin',
                headers: {
                    Accept: 'application/json',
                    'Content-Type': 'application/json',
                    'X-Requested-With': 'XMLHttpRequest',
                    'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
                },
                body: JSON.stringify({
                    provider,
                    registry,
                    username,
                    password,
                    editRegistry,
                    ...(serverOptions ? { selectedServers } : {}),
                }),
            });
            const body = (await response.json().catch(() => ({}))) as {
                ok?: boolean;
                registry?: string;
                changed?: string[];
                toast?: { type: ToastType; title: string; description?: string };
                message?: string;
                errors?: Record<string, string[]>;
            };
            if (response.status === 422 && body.errors) {
                errors = Object.fromEntries(Object.entries(body.errors).map(([key, messages]) => [key, messages[0]]));
                return;
            }
            if (!response.ok) {
                toast('error', 'Error', body.message ?? 'Something went wrong.');
                return;
            }
            errors = {};
            password = '';
            if (body.registry) {
                registry = body.registry;
            }
            if (body.changed?.length) {
                window.dispatchEvent(new CustomEvent(REGISTRY_LOGINS_CHANGED, { detail: { servers: body.changed } }));
            }
            if (body.toast) {
                toast(body.toast.type, body.toast.title, body.toast.description ?? '');
            }
            if (body.ok) {
                if (editRegistry === null) {
                    provider = 'custom';
                    registry = '';
                    username = '';
                    selectedServers = [];
                }
                onsuccess?.();
            }
        } finally {
            saving = false;
        }
    }
</script>

<div>
    <form onsubmit={login} class="flex flex-col gap-3">
        {#if serverOptions}
            <Listbox id="selectedServers" label="Servers" required multiple searchable portal bind:value={selectedServers}
                placeholder={serverOptions.length === 0 ? 'No reachable server to log in to' : 'Select servers'}
                searchPlaceholder="Search servers…" disabled={serverOptions.length === 0} options={serverOptions}
                error={errors.selectedServers} />
        {/if}
        {#if editRegistry === null}
            <Listbox id="provider-{uid}" label="Provider" portal value={provider} options={providerOptions} onchange={changeProvider} />
        {/if}
        {#if preset.hint}
            <p class="text-[12px] text-neutral-500 dark:text-fg-dim">{preset.hint}</p>
        {/if}
        <div class="grid gap-3 md:grid-cols-2">
            <Input id="registry" label="Registry" required placeholder={preset.placeholder} bind:value={registry}
                readonly={editRegistry !== null || preset.registry !== ''} error={errors.registry} />
            <Input id="username" label="Username" required bind:value={username} error={errors.username} />
        </div>
        {#if provider === 'google'}
            <Textarea id="password" label="Service account JSON key" rows={6} required monospace bind:value={password} error={errors.password} />
        {:else}
            <Input id="password" type="password" label="Password or token" required bind:value={password} error={errors.password} />
        {/if}
        <p class="text-[12px] text-neutral-500 dark:text-fg-dim">
            Coolify does not save the token. Docker saves the login on the server in
            <code>~/.docker/config.json</code>, encoded but not encrypted.
        </p>
        <div class="flex justify-end">
            <Button type="submit" class="button-highlighted" loading={saving}>
                {editRegistry ? 'Update login' : 'Log in'}
            </Button>
        </div>
    </form>
</div>
