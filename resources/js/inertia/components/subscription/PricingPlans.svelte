<script lang="ts">
    // livewire/subscription/pricing-plans.blade.php (Livewire\Subscription\PricingPlans): Subscribe starts a Stripe
    // checkout (SubscriptionController::checkout()) and opens its URL.
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import { postTeam } from '@/components/team/request';
    import Button from '@/components/ui/Button.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';

    let selected = $state<'monthly' | 'yearly'>('monthly');
    let subscribing = $state<string | null>(null);

    async function subscribe(type: 'dynamic-monthly' | 'dynamic-yearly'): Promise<void> {
        subscribing = type;
        try {
            const { ok, body } = await postTeam('/subscription/checkout', { type });
            if (ok && body.redirect) {
                window.location.href = keepSvelteUi(body.redirect);
            }
        } finally {
            subscribing = null;
        }
    }

    const features = [
        'Connect unlimited servers',
        'Deploy unlimited resources per server',
        'Transactional email notifications',
        'Support by email',
        'All upcoming platform features',
    ];
    const activeTab = 'bg-coollabs/10 text-coollabs ring-1 ring-coollabs/25 dark:bg-brand/15 dark:text-brand-light dark:ring-brand-light/25';
</script>

<div class="w-full">
    <SettingsSection title="Pay as you go" description="Dynamic pricing based on the number of servers connected to your team.">
        {#snippet actions()}
            <div class="flex h-8 items-center rounded-lg border border-neutral-200 bg-neutral-100 p-0.5 dark:border-white/[0.08] dark:bg-white/[0.035]">
                <button type="button" onclick={() => (selected = 'monthly')} class={['app-tab h-6! px-2.5!', selected === 'monthly' && activeTab]}>
                    Monthly
                </button>
                <button type="button" onclick={() => (selected = 'yearly')} class={['app-tab h-6! px-2.5!', selected === 'yearly' && activeTab]}>
                    Yearly
                </button>
            </div>
        {/snippet}

        <div class="grid gap-6 lg:grid-cols-[minmax(0,.8fr)_minmax(0,1.2fr)]">
            <div class="rounded-[10px] border border-neutral-200 bg-neutral-50 p-4 dark:border-white/[0.08] dark:bg-white/[0.05]">
                <p class="text-[11px] font-medium text-neutral-500 dark:text-fg-faint">Base price</p>
                <div class="mt-2 flex items-end gap-1.5">
                    {#if selected === 'monthly'}
                        <span class="text-2xl font-semibold tracking-tight">$5</span>
                    {:else}
                        <span class="text-2xl font-semibold tracking-tight">$4</span>
                    {/if}
                    <span class="pb-0.5 text-[12px] text-neutral-500 dark:text-fg-dim">per month</span>
                </div>
                <p class="mt-2 text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                    {#if selected === 'monthly'}
                        <span>$3 per additional server, billed monthly.</span>
                    {:else}
                        <span>$2.70 per additional server, billed annually.</span>
                    {/if}
                </p>

                <div class="mt-4">
                    {#if selected === 'monthly'}
                        <Button class="w-full justify-center" isHighlighted loading={subscribing === 'dynamic-monthly'} onclick={() => subscribe('dynamic-monthly')}>
                            Subscribe monthly
                        </Button>
                    {:else}
                        <Button class="w-full justify-center" isHighlighted loading={subscribing === 'dynamic-yearly'} onclick={() => subscribe('dynamic-yearly')}>
                            Subscribe yearly
                        </Button>
                    {/if}
                </div>
            </div>

            <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                {#each features as feature (feature)}
                    <div class="flex min-h-10 items-center gap-2.5 py-2 text-[12px]">
                        <Reicon name="check-circle" class="size-4 shrink-0 text-emerald-500" />
                        <span>{feature}</span>
                    </div>
                {/each}
            </div>
        </div>

        <p class="mt-5 text-[11px] leading-5 text-neutral-500 dark:text-fg-faint">
            Bring your own servers from any cloud provider or supported Linux machine. Prices exclude applicable
            taxes.
        </p>
    </SettingsSection>
</div>
