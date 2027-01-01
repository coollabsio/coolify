<script lang="ts">
    // components/server/provider-link-modal.blade.php: find the cloud provider resource of the server with a team
    // token (by ID or by the server IP), then link it.
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { requestJson } from '@/lib/http';
    import { showToasts, type ServerToast } from '@/lib/toast';
    import type { LinkableProvider } from './types';

    type Match = { name: string; id: number | string | null; status: string | null };

    let { provider, searchUrl, linkUrl, onlinked }: { provider: LinkableProvider; searchUrl: string; linkUrl: string; onlinked?: () => void } = $props();

    let open = $state(false);
    let token = $state<number | null>(null);
    let manualId = $state('');
    let searching = $state<'id' | 'ip' | null>(null);
    let searchError = $state<string | null>(null);
    let noMatch = $state(false);
    let matched = $state<Match | null>(null);

    async function search(byId: boolean): Promise<void> {
        searching = byId ? 'id' : 'ip';
        searchError = null;
        noMatch = false;
        matched = null;
        const answer = await requestJson<{ error: string | null; noMatch: boolean; match: Match | null }>(searchUrl, {
            method: 'POST',
            data: { provider: provider.provider, token, id: byId ? manualId : null, byId },
        });
        searching = null;
        if (answer) {
            searchError = answer.error;
            noMatch = answer.noMatch;
            matched = answer.match;
        }
    }

    async function link(): Promise<void> {
        const answer = await requestJson<{ linked: boolean; toasts: ServerToast[] }>(linkUrl, {
            method: 'POST',
            data: { provider: provider.provider, token, id: matched?.id === null || matched?.id === undefined ? null : String(matched.id) },
        });
        if (!answer) {
            return;
        }
        showToasts(answer.toasts);
        if (answer.linked) {
            matched = null;
            token = null;
            manualId = '';
            noMatch = false;
            searchError = null;
            open = false;
            onlinked?.();
        }
    }
</script>

<ModalInput title="Link to {provider.label}" bind:open>
    {#snippet content()}
        <button type="button"
            class="flex h-8 w-full items-center gap-2 rounded-md px-2 text-left text-[12px] text-neutral-600 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-dim dark:hover:bg-white/[0.06] dark:hover:text-fg">
            <Reicon name="plus" class="size-3.5" />
            {provider.label}
        </button>
    {/snippet}

    <div class="application-settings-form flex flex-col gap-4">
        <p class="text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
            Link this server to its {provider.label} resource for provider status and power controls.
        </p>

        <Listbox id="selected{provider.label}TokenId" label="{provider.label} token" placeholder="Select a token"
            options={provider.tokens} bind:value={token} />

        <div class="grid items-end gap-2 sm:grid-cols-[minmax(0,1fr)_auto]">
            <Input id="manual{provider.label}Id" label={provider.manualLabel} placeholder={provider.manualPlaceholder} bind:value={manualId} />
            <button type="button" class="button" onclick={() => search(true)} disabled={searching === 'id'}>
                {searching === 'id' ? 'Searching…' : 'Search ID'}
            </button>
        </div>

        <div class="flex items-center gap-3 text-[10px] uppercase tracking-wide text-neutral-400 dark:text-fg-faint">
            <span class="h-px flex-1 bg-neutral-200 dark:bg-white/[0.08]"></span>
            or
            <span class="h-px flex-1 bg-neutral-200 dark:bg-white/[0.08]"></span>
        </div>

        <button type="button" class="button justify-center" onclick={() => search(false)} disabled={searching === 'ip'}>
            {searching === 'ip' ? 'Searching…' : 'Search by server IP'}
        </button>

        {#if searchError}
            <Callout type="error" title="Provider search failed">{searchError}</Callout>
        {:else if noMatch}
            <Callout type="warning" title="No matching resource">
                Try another token, confirm the resource ID, or verify the server IP.
            </Callout>
        {:else if matched}
            <div class="rounded-lg border border-success/25 bg-success/5 p-3 dark:border-success/20 dark:bg-success/5">
                <div class="flex items-start justify-between gap-3">
                    <div class="min-w-0">
                        <p class="truncate text-[13px] font-semibold text-black dark:text-fg">{matched.name ?? 'Matched resource'}</p>
                        <p class="mt-1 text-[11px] text-neutral-500 dark:text-fg-dim">
                            {matched.id ?? 'Unknown ID'}
                            {#if matched.status}
                                <span class="px-1 text-neutral-300 dark:text-white/15">·</span>
                                {matched.status.charAt(0).toUpperCase() + matched.status.slice(1)}
                            {/if}
                        </p>
                    </div>
                    <StatusBadge label="Match found" type="success" />
                </div>
                <button type="button" class="button mt-3 button-highlighted" onclick={link}>Link resource</button>
            </div>
        {/if}
    </div>
</ModalInput>
