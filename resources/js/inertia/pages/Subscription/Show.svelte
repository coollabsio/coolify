<script lang="ts">
    // livewire/subscription/show.blade.php with livewire/subscription/actions.blade.php
    // (App\Http\Controllers\Web\Subscription\SubscriptionController::show()): plan, server limit, billing portal,
    // cancellation, and refund of the Coolify Cloud subscription of the team.
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import { onMount } from 'svelte';
    import SubscriptionNavbar, { type SubscriptionTab } from '@/components/subscription/SubscriptionNavbar.svelte';
    import { postTeam } from '@/components/team/request';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import ModalConfirmation, { type ConfirmationCheckbox } from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { trapFocus } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';
    import { submitConfirmation, type ConfirmationPayload } from '@/lib/confirmation';

    type Preview = {
        currency: string;
        due_now: number;
        unit_price: number;
        quantity: number;
        recurring_subtotal: number;
        recurring_tax: number;
        recurring_total: number;
        tax_description: string | null;
        billing_interval: string;
    };

    let props: {
        tabs: SubscriptionTab[];
        team: { id: number; name: string };
        isStripe: boolean;
        isCloud: boolean;
        plan: string;
        billingInterval: string;
        cancelAtPeriodEnd: boolean;
        serverCount: number;
        activeServers: number;
        serverOverflow: boolean;
        serverLimit: number;
        minServerLimit: number;
        maxServerLimit: number;
        canDeleteAccount: boolean;
        deleteAccountBlockers: string[];
        deleteAccountActions: string[];
        contactUrl: string;
    } = $props();
    const { team, minServerLimit, maxServerLimit } = $derived(props);

    // The Livewire properties of the server limit (server_limits, quantity) and the x-data of the adjust dialog.
    // svelte-ignore state_referenced_locally
    let current = $state(props.serverLimit);
    // svelte-ignore state_referenced_locally
    let qty = $state(props.serverLimit);
    let preview = $state<Preview | null>(null);
    let previewError = $state<string | null>(null);
    let loadingPreview = $state(false);
    let showModal = $state(false);
    const isReduction = $derived(qty < props.activeServers);
    const hasChanged = $derived(qty !== current);

    // wire:init="loadRefundEligibility"
    let refundCheckLoading = $state(true);
    let isRefundEligible = $state(false);
    let refundDaysRemaining = $state(0);
    let refundAlreadyUsed = $state(false);
    let nextBillingDate = $state<string | null>(null);
    onMount(async () => {
        const { ok, body } = await postTeam<{ isRefundEligible: boolean; refundDaysRemaining: number; refundAlreadyUsed: boolean; nextBillingDate: string | null }>(
            '/subscription/refund-eligibility', { teamId: team.id });
        if (ok) {
            isRefundEligible = body.isRefundEligible;
            refundDaysRemaining = body.refundDaysRemaining;
            refundAlreadyUsed = body.refundAlreadyUsed;
            nextBillingDate = body.nextBillingDate;
        }
        refundCheckLoading = false;
    });

    function fmt(cents: number | undefined): string {
        if (!preview || cents === undefined) {
            return '';
        }
        const currency = preview.currency;
        return currency === 'USD' ? '$' + (cents / 100).toFixed(2) : (cents / 100).toFixed(2) + ' ' + currency;
    }

    async function fetchPreview(): Promise<void> {
        if (qty < 2 || qty > 100 || qty === current) {
            return;
        }
        const quantity = qty;
        loadingPreview = true;
        preview = null;
        previewError = null;
        const { ok, body } = await postTeam<{ preview: Preview | null; error: string | null }>('/subscription/price-preview', { teamId: team.id, quantity });
        if (qty === quantity) {
            preview = ok ? body.preview : null;
            previewError = ok ? body.error : 'Could not load price preview. Refresh the page and try again.';
        }
        loadingPreview = false;
    }

    function openAdjust(): void {
        showModal = true;
    }
    function closeAdjust(): void {
        showModal = false;
        qty = current;
        preview = null;
        previewError = null;
    }

    async function updateQuantity(): Promise<true> {
        const { ok, body } = await postTeam<{ serverLimit: number; quantity: number }>('/subscription/quantity', { teamId: team.id, quantity: qty });
        if (ok) {
            // @success.window: the dialog closes and shows the new limit.
            if (body.toast?.type === 'success') {
                preview = null;
                showModal = false;
            }
            current = body.serverLimit;
            qty = body.toast?.type === 'success' ? body.serverLimit : body.quantity;
        }
        return true;
    }

    let openingPortal = $state(false);
    async function stripeCustomerPortal(): Promise<void> {
        openingPortal = true;
        try {
            const { ok, body } = await postTeam('/subscription/portal', { teamId: team.id });
            if (ok && body.redirect) {
                window.location.href = keepSvelteUi(body.redirect);
            }
        } finally {
            openingPortal = false;
        }
    }

    let resuming = $state(false);
    async function resumeSubscription(): Promise<void> {
        resuming = true;
        try {
            await submitConfirmation('/subscription/resume', { password: '', selectedActions: [] }, { data: { teamId: team.id } });
        } catch {
            // The error toast is shown.
        } finally {
            resuming = false;
        }
    }

    const confirm = (url: string) => (payload: ConfirmationPayload) => submitConfirmation(url, payload, { data: { teamId: team.id } });

    const deleteAccountCheckbox = $derived<ConfirmationCheckbox>({ id: 'deleteAccount', label: 'Delete my account', actions: props.deleteAccountActions });
    const refundableCheckboxes = $derived<ConfirmationCheckbox[]>([
        {
            id: 'refundLatestPayment',
            label: `Refund my latest payment (eligible for ${refundDaysRemaining} more days).`,
            defaultWarning: 'No refund will be issued for the remaining period.',
        },
        ...(props.canDeleteAccount ? [deleteAccountCheckbox] : []),
    ]);

    const titleId = $props.id();

    function trap(node: HTMLElement): { destroy(): void } {
        return { destroy: trapFocus(node) };
    }
</script>

<svelte:window onkeydown={(event) => { if (event.key === 'Escape' && showModal) closeAdjust(); }} />

<div class="application-settings-form w-full max-w-none">
    <SubscriptionNavbar title="Subscription" subtitle="Plan and billing for Coolify Cloud" tabs={props.tabs} />

    <div class="application-settings-workspace flex flex-col gap-6">
        {#if props.isStripe}
            <!-- Plan Overview -->
            <SettingsSection title="Plan and billing">
                <div class="flex flex-col gap-4">
                    <div class="space-y-3">
                        <div class="flex flex-wrap items-center gap-3">
                            <h2 class="text-lg! font-semibold!">{props.plan}</h2>
                            <span class="text-sm text-neutral-500">{props.billingInterval === 'yearly' ? 'Yearly' : 'Monthly'} billing</span>
                            {#if props.cancelAtPeriodEnd}
                                <StatusBadge type="warning" label="Cancelling at end of period" />
                            {:else}
                                <StatusBadge type="success" label="Active" />
                            {/if}
                        </div>
                        <div class="text-sm flex items-center gap-2 flex-wrap">
                            <span>
                                <span class="text-neutral-500">Active servers:</span>
                                <span class={['font-medium', props.serverOverflow ? 'text-red-500' : 'dark:text-white']}>{props.serverCount}</span>
                                <span class="text-neutral-500">/</span>
                                <span class="font-medium dark:text-white">{current}</span>
                                <span class="text-neutral-500">paid</span>
                            </span>
                            {#if refundCheckLoading}
                                <span class="text-neutral-500">&middot;</span>
                                <Loading compact text="Loading..." />
                            {:else if nextBillingDate}
                                <span class="text-neutral-500">&middot;</span>
                                <span class="text-neutral-500">
                                    {#if props.cancelAtPeriodEnd}
                                        Cancels on <span class="dark:text-white font-medium">{nextBillingDate}</span>
                                    {:else}
                                        Next billing <span class="dark:text-white font-medium">{nextBillingDate}</span>
                                    {/if}
                                </span>
                            {/if}
                        </div>
                    </div>

                    {#if props.serverOverflow}
                        <Callout type="danger" title="Server limit exceeded" class="mt-4">
                            You must delete {props.serverCount - current} servers or upgrade your
                            subscription. Excess servers will be deactivated.
                        </Callout>
                    {/if}

                    <div class="flex flex-wrap items-center gap-2">
                        <Button isHighlighted onclick={openAdjust}>Adjust server limit</Button>
                        <Button class="gap-2" onclick={stripeCustomerPortal} loading={openingPortal}>
                            <Reicon name="subscription" class="size-3.5" />
                            Open billing portal
                        </Button>
                    </div>

                    <!-- Adjust Server Limit Modal -->
                    {#if showModal}
                        <div use:portal class="fixed top-0 left-0 z-99 flex items-center justify-center w-screen h-screen p-4">
                            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
                            <div class="absolute inset-0 w-full h-full bg-black/20 backdrop-blur-xs" onclick={closeAdjust}></div>
                            <div use:trap role="dialog" aria-modal="true" aria-labelledby="{titleId}-adjust-server-limit-title"
                                class="application-settings-section application-settings-form relative flex max-h-[calc(100vh-2rem)] w-full max-w-xl flex-col shadow-modal">
                                <div class="flex min-h-11 shrink-0 items-center justify-between px-4">
                                    <h3 id="{titleId}-adjust-server-limit-title" class="text-[13px]! font-semibold!">Adjust server limit</h3>
                                    <button type="button" onclick={closeAdjust} aria-label="Close"
                                        class="flex size-7 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                                        <Reicon name="x" class="size-3.5" />
                                    </button>
                                </div>
                                <div class="application-settings-section-body relative w-auto space-y-4 overflow-y-auto p-4">
                                    <!-- Server count input -->
                                    <div>
                                        <label for="{titleId}-paid-servers" class="mb-1.5 block">Paid servers</label>
                                        <div class="flex items-center gap-3">
                                            <input id="{titleId}-paid-servers" type="number" min={minServerLimit} max={maxServerLimit} step="1"
                                                bind:value={qty}
                                                oninput={() => { preview = null; previewError = null; }}
                                                onchange={() => (qty = Math.min(maxServerLimit, Math.max(minServerLimit, Math.trunc(qty) || minServerLimit)))}
                                                class="h-8! w-24 rounded-lg! border-neutral-200! bg-white! px-2! py-0! text-center! text-[13px]! font-semibold! shadow-none! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.04]! dark:text-fg!">
                                            <Button isHighlighted disabled={!hasChanged || loadingPreview} onclick={fetchPreview}>
                                                Calculate Price
                                            </Button>
                                        </div>
                                    </div>

                                    {#if loadingPreview}
                                        <div>
                                            <Loading text="Loading price preview..." />
                                        </div>
                                    {/if}

                                    {#if !loadingPreview && previewError}
                                        <p role="alert" class="text-sm text-error">
                                            {previewError}
                                            If this happens again, please <a href={props.contactUrl} target="_blank" rel="noopener noreferrer" class="underline">contact us</a>.
                                        </p>
                                    {/if}

                                    {#if !loadingPreview && preview}
                                        <div class="space-y-4">
                                            <div>
                                                <div class="text-xs font-bold text-neutral-500 uppercase tracking-wide pb-1.5">Due now</div>
                                                <div class="flex justify-between gap-6 text-sm font-bold">
                                                    <span class="dark:text-white">Prorated charge</span>
                                                    <span class="dark:text-warning">{fmt(preview.due_now)}</span>
                                                </div>
                                                <p class="text-xs text-neutral-500 pt-1">Charged immediately to your payment method.</p>
                                            </div>
                                            <div>
                                                <div class="text-xs font-bold text-neutral-500 uppercase tracking-wide pb-1.5">
                                                    Next billing cycle
                                                    {#if nextBillingDate}
                                                        <span class="normal-case font-normal">&middot; {nextBillingDate}</span>
                                                    {/if}
                                                </div>
                                                <div class="space-y-1.5">
                                                    <div class="flex justify-between gap-6 text-sm">
                                                        <span class="text-neutral-500">{preview.quantity + ' servers × ' + fmt(preview.unit_price)}</span>
                                                        <span class="dark:text-white">{fmt(preview.recurring_subtotal)}</span>
                                                    </div>
                                                    {#if preview.tax_description}
                                                        <div class="flex justify-between gap-6 text-sm">
                                                            <span class="text-neutral-500">{preview.tax_description}</span>
                                                            <span class="dark:text-white">{fmt(preview.recurring_tax)}</span>
                                                        </div>
                                                    {/if}
                                                    <div class="flex justify-between gap-6 text-sm font-bold pt-1.5 border-t dark:border-coolgray-400 border-neutral-200">
                                                        <span class="dark:text-white">Total / <span>{preview.billing_interval === 'year' ? 'year' : 'month'}</span></span>
                                                        <span class="dark:text-white">{fmt(preview.recurring_total)}</span>
                                                    </div>
                                                </div>
                                            </div>

                                            <!-- Update Button with Confirmation -->
                                            <ModalConfirmation title="Confirm Server Limit Update" buttonTitle="Update Server Limit"
                                                onsubmit={updateQuantity} confirmWithText={false} confirmWithPassword={false}
                                                actions={['Your server limit will be updated immediately.', 'The prorated amount will be invoiced and charged now.']}
                                                warningMessage="This will update your subscription and charge the prorated amount to your payment method."
                                                step2ButtonText="Confirm &amp; Pay">
                                                {#snippet content()}
                                                    <Button class="w-full">Update Server Limit</Button>
                                                {/snippet}
                                            </ModalConfirmation>
                                        </div>
                                    {/if}

                                    {#if isReduction}
                                        <div>
                                            <Callout type="danger" title="Warning">
                                                Reducing below your active server count will deactivate excess servers.
                                            </Callout>
                                        </div>
                                    {/if}
                                </div>
                            </div>
                        </div>
                    {/if}
                </div>
            </SettingsSection>

            <SettingsSection title="Manage subscription">
                <!-- Cancel Subscription -->
                <section aria-labelledby="subscription-cancellation" class="flex flex-col gap-3">
                    <div class="space-y-1">
                        <h3 id="subscription-cancellation" class="text-sm! font-medium!">Cancel subscription</h3>
                        <p class="text-sm text-neutral-500">Keep access until the end of your billing period, or cancel immediately.</p>
                    </div>
                    <div class="flex flex-wrap items-center gap-2">
                        {#if props.cancelAtPeriodEnd}
                            <Button onclick={resumeSubscription} loading={resuming}>Resume Subscription</Button>
                        {:else}
                            <ModalConfirmation title="Cancel at End of Billing Period?" buttonTitle="Cancel at Period End"
                                onsubmit={confirm('/subscription/cancel-at-period-end')}
                                actions={[
                                    'Your subscription will remain active until the end of the current billing period.',
                                    'No further charges will be made after the current period.',
                                    'You can resubscribe at any time.',
                                ]} confirmationText={team.name}
                                confirmationLabel="Enter your team name to confirm"
                                shortConfirmationLabel="Team Name" step2ButtonText="Confirm Cancellation" />
                            {#if isRefundEligible}
                                {#key 'cancel-immediately-refundable'}
                                    <div>
                                        <ModalConfirmation title="Cancel Immediately?" buttonTitle="Cancel Immediately"
                                            isErrorButton onsubmit={confirm('/subscription/cancel-now')}
                                            checkboxes={refundableCheckboxes}
                                            actions={['Your subscription will be cancelled immediately.', 'All servers will be deactivated.']}
                                            confirmationText={team.name}
                                            confirmationLabel="Enter your team name to confirm"
                                            shortConfirmationLabel="Team Name" step2ButtonText="Permanently Cancel" />
                                    </div>
                                {/key}
                            {:else}
                                <div>
                                    <ModalConfirmation title="Cancel Immediately?" buttonTitle="Cancel Immediately"
                                        isErrorButton onsubmit={confirm('/subscription/cancel-now')}
                                        checkboxes={props.canDeleteAccount ? [deleteAccountCheckbox] : []}
                                        actions={[
                                            'Your subscription will be cancelled immediately.',
                                            'All servers will be deactivated.',
                                            'No refund will be issued for the remaining period.',
                                        ]} confirmationText={team.name}
                                        confirmationLabel="Enter your team name to confirm"
                                        shortConfirmationLabel="Team Name" step2ButtonText="Permanently Cancel" />
                                </div>
                            {/if}
                        {/if}
                    </div>
                    {#if props.cancelAtPeriodEnd}
                        <p class="text-sm text-neutral-500">Your subscription is set to cancel at the end of the billing period.</p>
                    {:else if props.isCloud && props.deleteAccountBlockers.length > 0}
                        <p class="text-sm text-neutral-500">To also delete your account, first: {props.deleteAccountBlockers.join(' ')}</p>
                    {/if}
                </section>

                <!-- Refund -->
                <section aria-labelledby="subscription-refund" class="mt-5 flex flex-col gap-3 border-t border-neutral-200 pt-5 dark:border-white/[0.08]">
                    <h3 id="subscription-refund" class="text-sm! font-medium!">Refund</h3>
                    {#if !refundCheckLoading && isRefundEligible}
                        <div class="flex flex-wrap items-center gap-2">
                            <ModalConfirmation title="Request Full Refund?" buttonTitle="Request Full Refund"
                                isErrorButton onsubmit={confirm('/subscription/refund')}
                                actions={[
                                    'Your latest payment will be fully refunded.',
                                    'Your subscription will be cancelled immediately.',
                                    'All servers will be deactivated.',
                                ]} confirmationText={team.name}
                                confirmationLabel="Enter your team name to confirm" shortConfirmationLabel="Team Name"
                                step2ButtonText="Confirm Refund & Cancel" />
                        </div>
                    {/if}
                    <div class="text-sm text-neutral-500">
                        {#if refundCheckLoading}
                            <Loading compact text="Checking refund eligibility..." />
                        {:else if isRefundEligible}
                            Eligible for a full refund &mdash; <strong class="dark:text-warning">{refundDaysRemaining}</strong> days remaining.
                        {:else if refundAlreadyUsed}
                            Refund already processed. Each team is eligible for one refund only.
                        {:else}
                            Not eligible for a refund.
                        {/if}
                    </div>
                </section>
            </SettingsSection>

            <div class="text-sm text-neutral-500">
                Need help? <a class="underline dark:text-white" href={props.contactUrl} target="_blank">Contact us.</a>
            </div>
        {/if}
    </div>
</div>
