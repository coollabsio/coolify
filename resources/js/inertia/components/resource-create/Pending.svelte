<script lang="ts" module>
    export type PendingProps = {
        type: string;
        destination: string;
        databaseImage: string | null;
        createOnLoad: boolean;
        pendingName: string | null;
        pendingLogo: string | null;
        pendingLogoDark: string | null;
    };
</script>

<script lang="ts">
    // The confirmation of livewire/project/resource/create.blade.php: a database or one-click service from a link.
    // The page creates it at once only when the user chose it on a Coolify page (createOnLoad, wire:init).
    import Button from '@/components/ui/Button.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { onMount } from 'svelte';
    import { openPage, post } from './api';

    let { pending, storeUrl }: { pending: PendingProps; storeUrl: string } = $props();

    // svelte-ignore state_referenced_locally (a failed creation shows the confirmation, as Livewire resets createOnLoad)
    let creating = $state(pending.createOnLoad);
    let busy = $state(false);

    async function create(): Promise<void> {
        if (busy) return;
        busy = true;
        const answer = await post<{ redirect?: string }>(storeUrl, {
            type: pending.type,
            destination: pending.destination,
            database_image: pending.databaseImage,
        });
        if (answer.redirect) {
            openPage(answer.redirect);
            return;
        }
        busy = false;
        creating = false;
    }

    // wire:init: one attempt per page load. A failed attempt shows the confirmation and does not retry.
    onMount(() => {
        if (pending.createOnLoad) {
            create();
        }
    });
</script>

<div class="mx-auto flex max-w-md flex-col items-center pt-24 text-center">
    {#if pending.pendingLogo}
        <img src={pending.pendingLogo} alt="" class={['mb-4 size-10 object-contain', pending.pendingLogoDark && 'dark:hidden']} />
        {#if pending.pendingLogoDark}
            <img src={pending.pendingLogoDark} alt="" class="mb-4 hidden size-10 object-contain dark:block" />
        {/if}
    {:else}
        <Reicon name="database" class="mb-4 size-8 text-neutral-400 dark:text-fg-faint" />
    {/if}
    {#if creating}
        <h2 class="empty-state-title">Creating {pending.pendingName}</h2>
        <p class="empty-state-description text-[13px]">Setting up the resource. You will be redirected when it is ready.</p>
        <Loading text="Creating..." class="mt-4" />
    {:else}
        <h2 class="empty-state-title">Create {pending.pendingName}?</h2>
        <p class="empty-state-description text-[13px]">This link creates a new resource. Nothing is created until you confirm.</p>
        {#if pending.databaseImage}
            <p class="empty-state-description font-mono text-[13px] break-all">{pending.databaseImage}</p>
        {/if}
        <Button isHighlighted onclick={create} loading={busy} class="mt-4">Create</Button>
    {/if}
</div>
