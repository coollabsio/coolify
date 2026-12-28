<script lang="ts" module>
    /** ServerTransferFinishController::data(). */
    export type TransferFinishData = {
        /** The team of the server: TransferFinishChanged goes to its channel, not to the session team. */
        teamId: number;
        openCount: number;
        totalCount: number;
        lastCheckedAt: string | null;
        openGroups: {
            label: string;
            items: {
                key: string;
                label: string;
                message: string | null;
                hint: string | null;
                error: string | null;
                details: { label: string; value: string }[];
                badgeLabel: string;
                badgeType: string;
                fixLabel: string | null;
                manualOnly: boolean;
                link: { href: string; label: string; external: boolean } | null;
            }[];
        }[];
        doneItems: { key: string; label: string; message: string | null }[];
        urls: { refresh: string; checkAll: string; step: string; finish: string };
    };
</script>

<script lang="ts">
    // livewire/server/transfer-finish.blade.php (Livewire\Server\TransferFinish): the "Finish the transfer" list.
    // It polls every 15 s while steps are open, and reloads on TransferFinishChanged.
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { clickOutside, visit } from '@/lib/shell.svelte';
    import { alpineFade } from '@/lib/transitions';
    import { listenTeamEvent } from './api';
    import { requestJson } from '@/lib/http';
    import { showToasts, type ServerToast } from '@/lib/toast';
    import { onPropReload } from '@/lib/propReload';

    let { data, canUpdate = false, serverUuid, teamId, refreshUrl: listRefreshUrl, onchanged }: {
        data: unknown;
        canUpdate?: boolean;
        serverUuid: string;
        /** The server team: TransferFinishChanged goes to its channel, not to the session team. */
        teamId: number;
        /** ServerTransferFinishController::refresh(), also while no list is open. */
        refreshUrl: string;
        onchanged?: () => void;
    } = $props();

    // svelte-ignore state_referenced_locally
    let finish = $state<TransferFinishData | null>(data as TransferFinishData | null);
    let details = $state<Record<string, boolean>>({});
    let menu = $state<string | null>(null);
    let showDone = $state(false);
    let checking = $state(false);

    onPropReload('transferFinish', () => (finish = data as TransferFinishData | null));

    const doneCount = $derived(finish ? finish.totalCount - finish.openCount : 0);
    const skipped = $derived((finish?.openGroups ?? []).flatMap((group) => group.items).map((step) => 'Skipped: ' + step.label));

    async function post(url: string, body: Record<string, unknown> = {}, quiet = false): Promise<void> {
        const answer = await requestJson<{ transferFinish: TransferFinishData | null; toasts: ServerToast[] }>(url, { method: 'POST', data: body, quiet });
        if (!answer) {
            return;
        }
        showToasts(answer.toasts);
        const wasOpen = finish !== null;
        finish = answer.transferFinish;
        if (wasOpen && finish === null) {
            onchanged?.();
        }
    }

    // Primitives, so a new answer with the same values does not re-run the effects below.
    const isOpen = $derived((finish?.openCount ?? 0) > 0);
    const refreshUrl = $derived(finish?.urls.refresh);

    // wire:init + wire:poll.15s="refreshSteps" while steps are open: refresh once, then every 15 s.
    $effect(() => {
        const url = refreshUrl;
        if (!isOpen || !url) {
            return;
        }
        untrack(() => post(url, {}, true));
        const timer = setInterval(() => document.visibilityState === 'visible' && post(url, {}, true), 15000);
        return () => clearInterval(timer);
    });

    // echo-private:team.{server team},TransferFinishChanged: Livewire listens also while no list is open, so a list
    // that a take back or another tab starts shows up.
    $effect(() => {
        const url = listRefreshUrl;
        return listenTeamEvent(teamId, 'TransferFinishChanged', (payload) => {
            if (payload.serverUuid === serverUuid) {
                post(url, {}, true);
            }
        });
    });

    async function checkAll(): Promise<void> {
        if (!finish) {
            return;
        }
        checking = true;
        await post(finish.urls.checkAll);
        checking = false;
    }

    function step(action: 'check' | 'fix' | 'done', key: string): void {
        menu = null;
        if (finish) {
            post(finish.urls.step, { action, key });
        }
    }

    async function finishTransfer(): Promise<true> {
        if (finish) {
            await post(finish.urls.finish);
        }
        return true;
    }
</script>

{#if finish}
    <div class="mb-4 rounded-lg p-4 ring-1 ring-neutral-200 dark:ring-white/[0.08]" data-testid="transfer-finish">
        <div class="flex flex-wrap items-start justify-between gap-3">
            <div class="min-w-0">
                <h3 class="text-sm font-semibold text-neutral-950 dark:text-fg">Finish the transfer</h3>
                <p class="mt-1 text-xs text-neutral-500 dark:text-fg-dim">
                    {doneCount} of {finish.totalCount} done.
                    {#if finish.openCount > 0}
                        Coolify checks the open steps every 30 seconds.
                    {/if}
                </p>
            </div>
            <div class="flex items-center gap-2">
                {#if finish.openCount > 0}
                    <span class="text-xs text-neutral-500 dark:text-fg-dim">
                        {finish.lastCheckedAt ? 'Checked ' + finish.lastCheckedAt : 'Checking…'}
                    </span>
                    {#if canUpdate}
                        <button type="button" class="icon-button" title="Check now" onclick={checkAll} disabled={checking}>
                            <Reicon name="refresh" />
                        </button>
                    {/if}
                {:else}
                    <Button isHighlighted onclick={() => finish && post(finish.urls.finish)} authDisabled={!canUpdate} disabled={!canUpdate}>
                        Finish the transfer
                    </Button>
                {/if}
            </div>
        </div>
        <div class="mt-3 h-1 overflow-hidden rounded-full bg-neutral-200 dark:bg-white/[0.08]">
            <div class="h-full rounded-full bg-success transition-all"
                style="width: {finish.totalCount > 0 ? Math.round((doneCount / finish.totalCount) * 100) : 0}%"></div>
        </div>

        {#each finish.openGroups as group (group.label)}
            <div class="mt-4">
                <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">{group.label}</p>
                <ul class="mt-1 flex flex-col divide-y divide-neutral-200 dark:divide-white/[0.06]">
                    {#each group.items as item (item.key)}
                        {@const hasMenu = !item.manualOnly || item.link !== null}
                        {@const hasDetails = !!item.hint || item.details.length > 0 || !!item.error}
                        <li class="py-2">
                            <div class="flex items-center gap-3">
                                <span class={['size-2 shrink-0 rounded-full', item.badgeType === 'warning' ? 'bg-warning' : 'bg-neutral-400 dark:bg-neutral-500']}
                                    title={item.badgeLabel} role="img" aria-label={item.badgeLabel}></span>
                                <div class="min-w-0 flex-1">
                                    <p class="truncate text-sm text-neutral-950 dark:text-fg">{item.label}</p>
                                    <p class="truncate text-xs text-neutral-500 dark:text-fg-dim">
                                        {item.message ?? item.hint}
                                        {#if hasDetails}
                                            <button type="button" class="ml-1 underline" onclick={() => (details[item.key] = !details[item.key])}>
                                                {details[item.key] ? 'Hide details' : 'Details'}
                                            </button>
                                        {/if}
                                    </p>
                                </div>
                                {#if canUpdate}
                                    <div class="flex shrink-0 items-center gap-1">
                                        {#if hasMenu}
                                            <div class="relative" use:clickOutside={() => menu === item.key && (menu = null)}>
                                                <button type="button" class="icon-button" title="More actions" aria-haspopup="menu"
                                                    aria-expanded={menu === item.key} onclick={() => (menu = menu === item.key ? null : item.key)}>
                                                    <Reicon name="dots-horizontal" />
                                                </button>
                                                {#if menu === item.key}
                                                    <div transition:alpineFade={{ duration: 150 }} role="menu"
                                                        class="listbox-panel top-full! right-0! left-auto! z-[90]! mt-1! w-40! min-w-40!">
                                                        {#if !item.manualOnly}
                                                            <button type="button" class="listbox-option justify-start!" role="menuitem" onclick={() => step('check', item.key)}>Check now</button>
                                                        {/if}
                                                        <button type="button" class="listbox-option justify-start!" role="menuitem" onclick={() => step('done', item.key)}>Mark as done</button>
                                                        {#if item.fixLabel && item.link}
                                                            <a href={item.link.href} use:visit={!item.link.external} target={item.link.external ? '_blank' : undefined}
                                                                rel={item.link.external ? 'noopener noreferrer' : undefined} class="listbox-option justify-start!" role="menuitem">{item.link.label}</a>
                                                        {/if}
                                                    </div>
                                                {/if}
                                            </div>
                                        {/if}
                                        {#if item.fixLabel}
                                            <Button onclick={() => step('fix', item.key)}>{item.fixLabel}</Button>
                                        {:else if item.link}
                                            <a href={item.link.href} use:visit={!item.link.external} target={item.link.external ? '_blank' : undefined}
                                                rel={item.link.external ? 'noopener noreferrer' : undefined} class="button">{item.link.label}</a>
                                        {:else if item.manualOnly}
                                            <Button onclick={() => step('done', item.key)}>Mark as done</Button>
                                        {/if}
                                    </div>
                                {/if}
                            </div>
                            {#if hasDetails && details[item.key]}
                                <div class="mt-2 ml-1 flex flex-col gap-1.5 text-xs text-neutral-600 dark:text-fg-dim">
                                    {#if item.hint && item.message}
                                        <p>{item.hint}</p>
                                    {/if}
                                    {#each item.details as detail (detail.label)}
                                        <div class="flex min-w-0 items-center gap-2">
                                            <span class="shrink-0">{detail.label}</span>
                                            <code class="min-w-0 truncate rounded bg-neutral-100 px-1.5 py-0.5 dark:bg-white/[0.06]">{detail.value}</code>
                                            <CopyButton value={detail.value} />
                                        </div>
                                    {/each}
                                    {#if item.error}
                                        <p class="break-words">{item.error}</p>
                                    {/if}
                                </div>
                            {/if}
                        </li>
                    {/each}
                </ul>
            </div>
        {/each}

        {#if doneCount > 0}
            <div class="mt-4">
                <button type="button" class="flex items-center gap-1 text-xs text-neutral-500 dark:text-fg-dim" onclick={() => (showDone = !showDone)}>
                    <Reicon name="chevron-down" class={['size-3 transition-transform', !showDone && '-rotate-90']} />
                    {doneCount} {doneCount === 1 ? 'step is' : 'steps are'} OK or done
                </button>
                {#if showDone}
                    <ul class="mt-1 flex flex-col gap-1">
                        {#each finish.doneItems as item (item.key)}
                            <li class="flex items-center gap-2 text-xs text-neutral-500 dark:text-fg-dim">
                                <Reicon name="check-circle" class="size-3.5 text-success" />
                                <span class="text-neutral-700 dark:text-fg">{item.label}</span>
                                <span class="truncate">{item.message}</span>
                            </li>
                        {/each}
                    </ul>
                {/if}
            </div>
        {/if}

        {#if finish.openCount > 0 && canUpdate}
            {@const openCount = finish.openCount}
            <div class="mt-4 flex justify-end">
                <ModalConfirmation title="Finish with open steps?" confirmWithText={false} confirmWithPassword={false} step2ButtonText="Finish the transfer"
                    actions={skipped} onsubmit={finishTransfer}>
                    {#snippet warningMessage()}
                        <strong>{openCount} steps are not OK or done.</strong> Coolify does not check them again. Webhooks, DNS records, or runners can still point to the other instance.
                    {/snippet}
                    {#snippet trigger()}
                        <button type="button" class="text-xs text-neutral-500 underline dark:text-fg-dim">Finish with open steps…</button>
                    {/snippet}
                </ModalConfirmation>
            </div>
        {/if}
    </div>
{/if}
