<script lang="ts">
    // The body of resources/views/livewire/layout-popups.blade.php. The dismissals use the same localStorage
    // keys as the Livewire version (popupSponsorship, popupNotification, popupRealtime), so they carry over.
    import { onMount, untrack } from 'svelte';
    import { alpineFade } from '@/lib/transitions';
    import { visit } from '@/lib/shell.svelte';
    import { toast } from '@/lib/toast';
    import Reicon from '@/components/ui/Reicon.svelte';
    import Banner from '@/components/ui/Banner.svelte';
    import Popup from './Popup.svelte';
    import type { LayoutPopupsProp } from './LayoutPopups.svelte';

    let { popups: props, teamId }: { popups: LayoutPopupsProp; teamId: number | null } = $props();

    const reminderCollapseAfter = 10000;

    /** The monthly reminders come back in another month than the dismissal (a timestamp in localStorage). */
    function shouldShowMonthlyPopup(storageKey: string): boolean {
        const disabledTimestamp = localStorage.getItem(storageKey);
        if (!disabledTimestamp || disabledTimestamp === 'false') {
            return true;
        }
        const disabledTime = parseInt(disabledTimestamp);
        if (isNaN(disabledTime)) {
            return true;
        }
        const now = new Date();
        const disabledDate = new Date(disabledTime);
        return now.getMonth() !== disabledDate.getMonth() || now.getFullYear() !== disabledDate.getFullYear();
    }

    // Alpine `popups`: whether the wrapper of each popup shows. The popup itself slides in on its own (Popup.svelte).
    // Read once, as Alpine init(): LayoutPopups.svelte mounts this component again on each page visit.
    let showSponsorship = $state(untrack(() => !props.isDevelopment) && shouldShowMonthlyPopup('popupSponsorship'));
    let showNotification = $state(shouldShowMonthlyPopup('popupNotification'));
    // Alpine shows the warning only for `popups.realtime === true`; a dismissal stores a string.
    let showRealtime = $state(false);
    const realtimeDismissed = Boolean(localStorage.getItem('popupRealtime'));

    let sponsorshipCompact = $state(false);
    let notificationCompact = $state(false);

    let sponsorshipVisible = $state(false);
    let notificationVisible = $state(false);
    let realtimeVisible = $state(false);

    function disableSponsorship(): void {
        sponsorshipVisible = false;
        localStorage.setItem('popupSponsorship', Date.now().toString());
    }

    function disableNotification(): void {
        notificationVisible = false;
        localStorage.setItem('popupNotification', Date.now().toString());
    }

    function disableRealtime(): void {
        realtimeVisible = false;
        localStorage.setItem('popupRealtime', 'disabled');
    }

    onMount(() => {
        const timers: ReturnType<typeof setTimeout>[] = [];
        if (showSponsorship) {
            timers.push(setTimeout(() => (sponsorshipCompact = true), reminderCollapseAfter));
        }
        if (showNotification) {
            timers.push(setTimeout(() => (notificationCompact = true), reminderCollapseAfter));
        }

        // Settings > Advanced has a button that shows the sponsorship reminder again.
        const onShowSponsorshipReminder = () => {
            showSponsorship = true;
            sponsorshipCompact = false;
            sponsorshipVisible = true;
        };
        window.addEventListener('show-sponsorship-reminder', onShowSponsorshipReminder);

        // The warning shows when Reverb is not connected after six checks, two seconds apart.
        let checkPusherInterval: ReturnType<typeof setInterval> | null = null;
        if (!realtimeDismissed) {
            let checkNumber = 1;
            checkPusherInterval = setInterval(() => {
                const echo = window.Echo as { connector?: { pusher?: { connection?: { state?: string } } } } | undefined;
                if (!echo) {
                    return;
                }
                if (echo.connector?.pusher?.connection?.state === 'connected') {
                    showRealtime = false;
                    return;
                }
                checkNumber++;
                if (checkNumber > 5) {
                    showRealtime = true;
                    console.error(
                        'Coolify could not connect to its real-time service. This will cause unusual problems on the UI if not fixed! Please check the related documentation (https://coolify.io/docs/knowledge-base/cloudflare/tunnels/overview) or get help on Discord (https://coollabs.io/discord).)',
                    );
                }
            }, 2000);
        }

        // GET /realtime broadcasts App\Events\TestEvent to the team (Controller::realtime_test).
        const channel = teamId !== null ? window.Echo?.private(`team.${teamId}`) : undefined;
        const onTestEvent = () => toast('success', 'Success', 'Realtime events configured!');
        channel?.listen('TestEvent', onTestEvent);

        // The return URL of a completed Stripe Checkout.
        if (props.subscriptionActivated) {
            window.toast?.('Welcome onboard!', {
                type: 'success',
                description: 'Your subscription has been activated. It could take a few seconds before it is fully active.',
                persistent: true,
            });
        }

        return () => {
            timers.forEach(clearTimeout);
            window.removeEventListener('show-sponsorship-reminder', onShowSponsorshipReminder);
            if (checkPusherInterval) {
                clearInterval(checkPusherInterval);
            }
            channel?.stopListening('TestEvent', onTestEvent);
        };
    });

    const linkClass =
        'font-medium text-coollabs underline decoration-coollabs/30 underline-offset-2 transition-colors hover:text-coollabs-100 dark:text-brand-light dark:decoration-brand-light/30 dark:hover:text-brand-light/90';
    const dismissClass =
        'absolute top-3 right-3 flex size-7 items-center justify-center rounded-full text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg';
</script>

<div>
    {#if props.realtimeWarning}
        <span style:display={showRealtime ? null : 'none'}>
            <Popup bind:visible={realtimeVisible}>
                <div
                    class="relative mx-auto flex w-full max-w-2xl flex-col gap-5 overflow-hidden rounded-2xl border border-red-200 bg-white p-5 shadow-modal sm:p-6 dark:border-red-500/20 dark:bg-surface">
                    <button type="button" aria-label="Dismiss real-time connection warning" class={dismissClass} onclick={disableRealtime}>
                        <Reicon name="x" class="size-3.5" />
                    </button>

                    <div class="flex items-start gap-4 pr-8">
                        <div
                            class="hidden size-12 shrink-0 items-center justify-center rounded-xl border border-red-200 bg-red-50 text-red-600 sm:flex dark:border-red-500/20 dark:bg-red-500/10 dark:text-red-400">
                            <Reicon name="alert-triangle" class="size-6" />
                        </div>
                        <div class="min-w-0">
                            <h2 class="text-[15px]! leading-5! font-semibold! text-black dark:text-fg">
                                Cannot connect to real-time service
                            </h2>
                            <p class="mt-1 text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                                This will cause unusual problems on the UI. Open the
                                <a class={linkClass} href="https://coolify.io/docs/knowledge-base/server/firewall" target="_blank"
                                    rel="noopener noreferrer">required ports</a>
                                or get help on
                                <a class={linkClass} href="https://coollabs.io/discord" target="_blank" rel="noopener noreferrer">Discord</a>.
                            </p>
                        </div>
                    </div>

                    <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-end">
                        <a target="_blank" rel="noopener noreferrer" href="https://coolify.io/docs/knowledge-base/server/firewall"
                            class="button h-9 justify-center sm:min-w-28">
                            View docs
                        </a>
                        <button type="button"
                            class="button h-9 justify-center bg-red-600! text-white! ring-1 ring-red-600/25 hover:bg-red-700! sm:min-w-40 dark:bg-red-500! dark:ring-red-500/30 dark:hover:bg-red-400!"
                            onclick={disableRealtime}>
                            Acknowledge &amp; disable
                        </button>
                    </div>
                </div>
            </Popup>
        </span>
    {/if}
    {#if props.sponsorship}
        <span style:display={showSponsorship ? null : 'none'}>
            <Popup bind:visible={sponsorshipVisible}>
                <div class={[
                    'relative mx-auto flex w-full flex-col overflow-hidden rounded-2xl border border-neutral-200 bg-white shadow-modal transition-all duration-300 dark:border-white/[0.1] dark:bg-surface',
                    sponsorshipCompact ? 'max-w-sm gap-3 p-4' : 'max-w-2xl gap-5 p-5 sm:p-6',
                ]}>
                    <button type="button" aria-label="Dismiss sponsorship reminder" class={dismissClass} onclick={disableSponsorship}>
                        <Reicon name="x" class="size-3.5" />
                    </button>

                    <div class="flex items-start gap-4 pr-8">
                        {#if !sponsorshipCompact}
                            <div transition:alpineFade
                                class="hidden size-12 shrink-0 items-center justify-center rounded-xl border border-neutral-200 bg-neutral-50 sm:flex dark:border-white/[0.08] dark:bg-white/[0.04]">
                                <img src="/heart.png" alt="" class="size-9" />
                            </div>
                        {/if}
                        <div class="min-w-0">
                            <h2 class="text-[15px]! leading-5! font-semibold! text-black dark:text-fg">
                                Love Coolify? Support our work.
                            </h2>
                            {#if !sponsorshipCompact}
                                <p transition:alpineFade class="mt-1 text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                                    Coolify is profitable thanks to <span class="font-semibold text-coollabs dark:text-brand-light">you</span>. Your support
                                    helps us build more features and keep improving the project.
                                </p>
                            {/if}
                        </div>
                    </div>

                    <div class="flex flex-col gap-2 sm:flex-row sm:items-center">
                        <a target="_blank" href="https://github.com/sponsors/coollabsio" class="button button-highlighted h-9 justify-center sm:flex-1">
                            GitHub Sponsors
                        </a>
                        {#if !sponsorshipCompact}
                            <a transition:alpineFade target="_blank"
                                href="https://opencollective.com/coollabsio/donate?interval=month&amount=10&name=&legalName=&email="
                                class="button h-9 justify-center sm:flex-1">
                                Open Collective
                            </a>
                            <a transition:alpineFade href="https://donate.stripe.com/8x2bJ104ifmB9kB45u38402" target="_blank"
                                class="button h-9 justify-center sm:flex-1">
                                Stripe
                            </a>
                            <button transition:alpineFade type="button"
                                class="h-9 cursor-pointer px-2 text-[12px] font-medium text-neutral-500 transition-colors hover:text-black sm:shrink-0 dark:text-fg-dim dark:hover:text-fg"
                                onclick={disableSponsorship}>
                                Maybe next time
                            </button>
                        {/if}
                    </div>
                </div>
            </Popup>
        </span>
    {/if}
    {#if props.subscriptionCancelled}
        <Banner>
            <div class="flex items-center gap-2">
                <svg class="w-5 h-5 text-red-500 shrink-0" fill="currentColor" viewBox="0 0 20 20">
                    <path fill-rule="evenodd"
                        d="M10 18a8 8 0 100-16 8 8 0 000 16zM8.707 7.293a1 1 0 00-1.414 1.414L8.586 10l-1.293 1.293a1 1 0 101.414 1.414L10 11.414l1.293 1.293a1 1 0 001.414-1.414L11.414 10l1.293-1.293a1 1 0 00-1.414-1.414L10 8.586 8.707 7.293z"
                        clip-rule="evenodd" />
                </svg>
                <span><span class="font-bold text-red-600 dark:text-red-500">Subscription Error.</span> Something went wrong. Please try
                    again or <a class="underline font-medium text-black dark:text-white" href={props.contactUrl} target="_blank">contact support</a>.</span>
            </div>
        </Banner>
    {/if}
    {#if props.subscriptionPastDue}
        <Banner closable={false}>
            <div><span class="font-bold text-red-600 dark:text-red-500">WARNING:</span> Your subscription is in over-due. If your
                latest
                payment is not paid within a week, all automations <span class="font-bold text-red-600 dark:text-red-500">will
                    be deactivated</span>. Visit <a href={props.subscriptionUrl} use:visit
                    class="underline font-medium text-black dark:text-white">/subscription</a> to check your subscription status or pay
                your
                invoice (or check your email for the invoice).
            </div>
        </Banner>
    {/if}
    {#if props.serverOverflow}
        <Banner closable={false}>
            <div><span class="font-bold text-red-600 dark:text-red-500">WARNING:</span> The number of active servers exceeds the limit
                covered by your payment. If not resolved, some of your servers <span class="font-bold text-red-600 dark:text-red-500">will
                    be deactivated</span>. Visit <a href={props.subscriptionUrl} use:visit
                    class="underline font-medium text-black dark:text-white">/subscription</a> to update your subscription or remove some
                servers.
            </div>
        </Banner>
    {/if}
    {#if props.notificationReminder}
        <span style:display={showNotification ? null : 'none'}>
            <Popup bind:visible={notificationVisible}>
                <div class={[
                    'relative mx-auto flex w-full flex-col overflow-hidden rounded-2xl border border-neutral-200 bg-white shadow-modal transition-all duration-300 dark:border-white/[0.1] dark:bg-surface',
                    notificationCompact ? 'max-w-sm gap-3 p-4' : 'max-w-2xl gap-5 p-5 sm:p-6',
                ]}>
                    <button type="button" aria-label="Dismiss notifications reminder" class={dismissClass} onclick={disableNotification}>
                        <Reicon name="x" class="size-3.5" />
                    </button>

                    <div class="flex items-start gap-4 pr-8">
                        {#if !notificationCompact}
                            <div transition:alpineFade
                                class="hidden size-12 shrink-0 items-center justify-center rounded-xl border border-amber-200 bg-amber-50 text-amber-700 sm:flex dark:border-warning/20 dark:bg-warning/10 dark:text-warning">
                                <Reicon name="alert-triangle" class="size-6" />
                            </div>
                        {/if}
                        <div class="min-w-0">
                            <h2 class="text-[15px]! leading-5! font-semibold! text-black dark:text-fg">
                                No notifications enabled
                            </h2>
                            {#if !notificationCompact}
                                <p transition:alpineFade class="mt-1 text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                                    Enable at least one notification channel so you receive important alerts.
                                    Visit
                                    <a href={props.notificationsUrl} use:visit class={linkClass}>notifications</a>
                                    to get started.
                                </p>
                            {/if}
                        </div>
                    </div>

                    <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-end">
                        <a href={props.notificationsUrl} use:visit class="button h-9 justify-center sm:min-w-28">
                            Open notifications
                        </a>
                        {#if !notificationCompact}
                            <button transition:alpineFade type="button" class="button h-9 justify-center sm:min-w-32" onclick={disableNotification}>
                                Accept and close
                            </button>
                        {/if}
                    </div>
                </div>
            </Popup>
        </span>
    {/if}
</div>
