<script lang="ts" module>
    export type CloudTokenData = {
        uuid: string;
        name: string;
        description: string | null;
        provider: string;
        providerLabel: string;
        providerName: string;
        createdAt: string;
        canUpdate: boolean;
        canDelete: boolean;
        urls: { show: string; update: string; validate: string; delete: string };
    };
</script>

<script lang="ts">
    // livewire/security/cloud-provider-token/show.blade.php in modal mode (the edit dialog of a row of the list).
    import { router, useForm } from '@inertiajs/svelte';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import type { ConfirmationPayload } from '@/lib/confirmation';
    import { postAction } from './api';

    let { token, ondeleted }: { token: CloudTokenData; ondeleted?: () => void } = $props();

    // svelte-ignore state_referenced_locally
    const form = useForm({ name: token.name, description: token.description ?? '' });
    // svelte-ignore state_referenced_locally
    let synced = $state({ name: token.name, description: token.description ?? '' });
    let validating = $state(false);

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        form.transform((data) => ({ ...data, from: 'list' })).post(token.urls.update, {
            preserveScroll: true,
            preserveState: true,
            only: ['tokens', 'errors'],
            onFinish: () => {
                synced = { name: form.name, description: form.description };
            },
        });
    }

    async function validate(): Promise<void> {
        validating = true;
        try {
            await postAction(token.urls.validate);
        } catch {
            // The error toast is shown.
        } finally {
            validating = false;
        }
    }

    async function remove(payload: ConfirmationPayload): Promise<true> {
        const body = await postAction(token.urls.delete, { from: 'list' }, payload);
        if (body.deleted) {
            ondeleted?.();
            router.reload({ only: ['tokens'] });
        }

        return true;
    }
</script>

<form onsubmit={submit} class="flex flex-col gap-4">
    <div class="grid gap-4 lg:grid-cols-2">
        <Input id="name" label="Name" required disabled={!token.canUpdate}
            bind:value={form.name} dirty={form.name !== synced.name} error={form.errors.name} />
        <Input id="description" label="Description" disabled={!token.canUpdate}
            bind:value={form.description} dirty={form.description !== synced.description} error={form.errors.description} />
        <Input readonly label="Provider" value={token.providerName} />
        <Input readonly label="Created" value={token.createdAt} />
    </div>
    <div class="flex items-center justify-between gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
        <div class="flex items-center gap-2">
            {#if token.canDelete}
                <ModalConfirmation title="Confirm Token Deletion?" isErrorButton buttonTitle="Delete"
                    actions={['This cloud provider token will be permanently deleted.']}
                    confirmationText={token.name} confirmWithPassword={false}
                    step2ButtonText="Delete token" onsubmit={remove} />
            {/if}
            <Button type="button" loading={validating} onclick={validate}>Validate</Button>
        </div>
        <Button type="submit" isHighlighted loading={form.processing}>Save changes</Button>
    </div>
</form>
