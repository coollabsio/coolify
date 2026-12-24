<script lang="ts" module>
    /** Web\Security\RegistryCredentialController::index(). */
    export type RegistryCredentialData = {
        uuid: string;
        name: string;
        registry: string;
        username: string;
        workloadsCount: number;
        updateUrl: string | null;
        deleteUrl: string | null;
    };
</script>

<script lang="ts">
    // livewire/security/registry-credential-form.blade.php (Livewire\Security\RegistryCredentialForm): creates a
    // registry credential, or edits one when it gets it.
    import { untrack } from 'svelte';
    import { requestCreate } from '@/components/server-create/api';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';

    let { credential = null, defaultRegistry, url, onsaved }: {
        credential?: RegistryCredentialData | null;
        defaultRegistry: string;
        url: string;
        onsaved: () => void;
    } = $props();

    const initial = untrack(() => ({
        name: credential?.name ?? '',
        registry: credential?.registry ?? defaultRegistry,
        username: credential?.username ?? '',
        password: '',
    }));
    type Field = keyof typeof initial;
    let form = $state({ ...initial });
    // The form as the server last saw it (wire:dirty).
    let snapshot = $state({ ...initial });
    let errors = $state<Partial<Record<Field, string>>>({});
    let saving = $state(false);
    const dirty = (field: Field): boolean => form[field] !== snapshot[field];

    async function save(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        saving = true;
        const answer = await requestCreate<{ registry?: string }>(url, { data: { ...form } });
        saving = false;
        if (!answer) {
            return;
        }
        form.registry = answer.registry ?? form.registry;
        errors = answer.errors ?? {};
        if (!answer.errors) {
            form = credential ? { ...form, password: '' } : { ...initial };
            onsaved();
        }
        snapshot = { ...form };
    }
</script>

<div class="w-full">
    <form class="application-settings-form flex w-full flex-col gap-4" onsubmit={save}>
        <div class="grid gap-4 lg:grid-cols-2">
            <Input required id="name" label="Name" placeholder="GitHub Container Registry" readonly={saving}
                bind:value={form.name} dirty={dirty('name')} error={errors.name} />
            <Input required id="registry" label="Registry" placeholder="ghcr.io" readonly={saving}
                bind:value={form.registry} dirty={dirty('registry')} error={errors.registry}
                helper="The registry host, with a port if it needs one. Use docker.io for Docker Hub." />
            <Input required id="username" label="Username" autocomplete="off" readonly={saving}
                bind:value={form.username} dirty={dirty('username')} error={errors.username} />
            <Input required={!credential} type="password" id="password" label="Password or token" autocomplete="new-password" readonly={saving}
                placeholder={credential ? 'Leave blank to keep the current password' : 'Paste a password or an access token'}
                bind:value={form.password} dirty={dirty('password')} error={errors.password}
                helper="Use a token that can pull images, and push them if Git applications push their builds with it." />
        </div>
        <div class="flex justify-end">
            <Button type="submit" isHighlighted loading={saving}>Save</Button>
        </div>
    </form>
</div>
