<script lang="ts">
    // livewire/subscription/index.blade.php (App\Http\Controllers\Web\Subscription\SubscriptionController::index()).
    // With a subscription row, the page first asks Stripe for its status (wire:init="getStripeStatus").
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import { onMount } from 'svelte';
    import PricingPlans from '@/components/subscription/PricingPlans.svelte';
    import SubscriptionNavbar, { type SubscriptionTab } from '@/components/subscription/SubscriptionNavbar.svelte';
    import { postTeam } from '@/components/team/request';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSections from '@/components/ui/skeleton/SettingsSections.svelte';
    import { router } from '@inertiajs/svelte';

    let { tabs, isAdmin, alreadySubscribed, hasSubscription, contactUrl }: {
        tabs: SubscriptionTab[];
        isAdmin: boolean;
        alreadySubscribed: boolean;
        hasSubscription: boolean;
        contactUrl: string;
    } = $props();

    // svelte-ignore state_referenced_locally (mount(): only an existing subscription row needs the status check)
    let loading = $state(alreadySubscribed);
    let isUnpaid = $state(false);
    let isCancelled = $state(false);

    onMount(async () => {
        if (!loading || !isAdmin) {
            return;
        }
        try {
            const { ok, body } = await postTeam<{ isUnpaid?: boolean; isCancelled?: boolean }>('/subscription/status', {});
            if (ok && body.redirect) {
                router.visit(body.redirect);
                return;
            }
            isUnpaid = !!body.isUnpaid;
            isCancelled = !!body.isCancelled;
        } finally {
            loading = false;
        }
    });

    let openingPortal = $state(false);
    async function stripeCustomerPortal(): Promise<void> {
        openingPortal = true;
        try {
            const { ok, body } = await postTeam('/subscription/portal', {});
            if (ok && body.redirect) {
                window.location.href = keepSvelteUi(body.redirect);
            }
        } finally {
            openingPortal = false;
        }
    }
</script>

<div class="application-settings-form w-full max-w-none">
    <SubscriptionNavbar title="Subscription" subtitle="Choose a plan for Coolify Cloud" {tabs} />

    {#if isAdmin}
        {#if loading}
            <div>
                <SettingsSections count={2} label="Loading your subscription status" />
            </div>
        {:else if isUnpaid}
            <SettingsSection title="Payment failed" description="Your latest Coolify Cloud payment could not be processed.">
                <Callout type="danger" title="Subscription payment is past due">
                    Update the payment method or settle the outstanding invoice in the billing portal.
                </Callout>
                <div class="mt-4">
                    <Button onclick={stripeCustomerPortal} isHighlighted loading={openingPortal}>Open billing
                        portal</Button>
                </div>
            </SettingsSection>
        {:else}
            {#if isCancelled || !hasSubscription}
                <Callout type="warning" title="No active subscription" class="mb-6">
                    Choose a plan to continue using Coolify Cloud.
                </Callout>
            {/if}
            <!-- Stripe is the only cloud provider; always render pricing so the page is never blank. -->
            <PricingPlans />
        {/if}
    {:else}
        <SettingsSection title="Subscription" description="Only team administrators can manage billing and plan limits.">
            <Callout type="danger" title="Insufficient Permissions">
                You are not an admin so you cannot manage your Team's subscription. If this does not make sense, please
                <a class="underline dark:text-white" href={contactUrl} target="_blank" rel="noopener noreferrer">contact us</a>.
            </Callout>
        </SettingsSection>
    {/if}
</div>
