<div class="application-settings-form w-full max-w-none">
    <x-slot:title>
        Subscribe | Coolify
    </x-slot>

    <x-dashboard.navbar section="subscription" title="Subscription"
        subtitle="Choose a plan for Coolify Cloud" />

    @if (auth()->user()->isAdminFromSession())
        @if ($loading)
            <div wire:init="getStripeStatus">
                <x-skeleton.settings-sections :count="2" label="Loading your subscription status" />
            </div>
        @else
            @if ($isUnpaid)
                <x-application.settings-section title="Payment failed"
                    description="Your latest Coolify Cloud payment could not be processed.">
                    <x-callout type="danger" title="Subscription payment is past due">
                        Update the payment method or settle the outstanding invoice in the billing portal.
                    </x-callout>
                    <div class="mt-4">
                        <x-forms.button wire:click="stripeCustomerPortal" isHighlighted>Open billing
                            portal</x-forms.button>
                    </div>
                </x-application.settings-section>
            @else
                @if ($isCancelled || ! data_get(currentTeam(), 'subscription'))
                    <x-callout type="warning" title="No active subscription" class="mb-6">
                        Choose a plan to continue using Coolify Cloud.
                    </x-callout>
                @endif
                {{-- Stripe is the only cloud provider; always render pricing so the page is never blank. --}}
                <livewire:subscription.pricing-plans />
            @endif
        @endif
    @else
        <x-application.settings-section title="Subscription"
            description="Only team administrators can manage billing and plan limits.">
            <x-callout type="danger" title="Insufficient Permissions">
                You are not an admin so you cannot manage your Team's subscription. If this does not make sense, please
                <a class="underline dark:text-white" href="{{ config('constants.urls.contact') }}"
                    target="_blank">contact us</a>.
            </x-callout>
        </x-application.settings-section>
    @endif
</div>
