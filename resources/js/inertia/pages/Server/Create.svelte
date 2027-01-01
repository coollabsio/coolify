<script lang="ts">
    // livewire/server/create-page.blade.php and livewire/server/create.blade.php (Livewire\Server\CreatePage,
    // Livewire\Server\Create): pick a method, then the form of livewire/server/new/by-*.blade.php.
    import type { CloudProvider } from '@/components/cloud-provider-token/CreateForm.svelte';
    import DigitalOceanForm from '@/components/server-create/DigitalOceanForm.svelte';
    import HetznerForm from '@/components/server-create/HetznerForm.svelte';
    import HostingerForm from '@/components/server-create/HostingerForm.svelte';
    import LimitReached from '@/components/server-create/LimitReached.svelte';
    import ManualForm, { type ManualFormProps } from '@/components/server-create/ManualForm.svelte';
    import TokenPicker, { type ProviderToken } from '@/components/server-create/TokenPicker.svelte';
    import type { CloudFormProps } from '@/components/server-create/types';
    import VultrForm from '@/components/server-create/VultrForm.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import BackLink from '@/components/ui/BackLink.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';

    type CloudProps = {
        type: 'hetzner' | 'vultr' | 'digital-ocean' | 'hostinger';
        provider: CloudProvider;
        providerLabel: string;
        teamId: number | null;
        tokens: ProviderToken[];
        tokenStoreUrl: string;
        selectAnotherTokenUrl: string;
        form: CloudFormProps | null;
    };

    let { type, limitReached, canViewProviders, hetznerLogo, subscriptionUrl, urls, manual, cloud }: {
        type: 'manual' | CloudProps['type'] | null;
        urls: Record<'create' | 'servers' | 'manual' | CloudProps['type'], string>;
        limitReached: boolean;
        canViewProviders: boolean;
        hetznerLogo: string;
        subscriptionUrl: string;
        manual: ManualFormProps | null;
        cloud: CloudProps | null;
    } = $props();

    const card = 'group flex min-h-32 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:no-underline hover:shadow-md dark:border-white/[0.08] dark:hover:border-white/[0.14]';
</script>

<div>
    <div class="w-full">
        <!-- Same header as the Add cluster server page (node/onboarding). -->
        <header class="mb-5">
            <BackLink href={type ? urls.create : urls.servers}>
                {type ? 'Change method' : 'Servers'}
            </BackLink>
            <h1 class="text-[24px]! leading-7! font-semibold! tracking-tight!">Add Docker server</h1>
            <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">Connect a Docker host over SSH, or provision one with a cloud provider.</p>
        </header>

        {#if !type}
            <div class="application-settings-form flex flex-col gap-6">
                <SettingsSection title="Connect your server" helper="Connect a server you already manage." flush>
                    <div class="grid grid-cols-1 gap-3 p-3 sm:grid-cols-2 lg:grid-cols-4">
                        <AppLink href={urls.manual} class="{card} dark:bg-white/[0.05]">
                            <div class="flex items-start">
                                <span
                                    class="resource-glyph flex size-8 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500">
                                    <Reicon name="servers" />
                                </span>
                            </div>
                            <div class="mt-auto pt-5">
                                <h3 class="text-[13px]! font-semibold! text-black dark:text-fg">IP address or domain</h3>
                                <p class="mt-1 text-[11px] leading-4 text-neutral-500 dark:text-fg-faint">
                                    Connect an existing server over SSH.
                                </p>
                            </div>
                        </AppLink>
                    </div>
                </SettingsSection>

                {#if canViewProviders}
                    <SettingsSection title="Provision a server" helper="Create a server with a cloud provider." flush>
                        <div class="grid grid-cols-1 gap-3 p-3 sm:grid-cols-2 lg:grid-cols-4">
                            <AppLink href={urls.hetzner} class="{card} dark:bg-white/[0.05]">
                                <div class="flex items-start">
                                    <img src={hetznerLogo} alt="Hetzner" class="size-8">
                                </div>
                                <div class="mt-auto pt-5">
                                    <h3 class="text-[13px]! font-semibold! text-black dark:text-fg">Hetzner</h3>
                                    <p class="mt-1 text-[11px] leading-4 text-neutral-500 dark:text-fg-faint">
                                        Provision from Hetzner Cloud.
                                    </p>
                                </div>
                            </AppLink>

                            <AppLink href={urls.vultr} class="{card} dark:bg-white/[0.05]">
                                <div class="flex items-start">
                                    <img src="https://www.vultr.com/media/logo_ondark.svg" alt="Vultr"
                                        class="h-8 w-20 object-contain object-left">
                                </div>
                                <div class="mt-auto pt-5">
                                    <h3 class="text-[13px]! font-semibold! text-black dark:text-fg">Vultr</h3>
                                    <p class="mt-1 text-[11px] leading-4 text-neutral-500 dark:text-fg-faint">
                                        Provision from Vultr Cloud.
                                    </p>
                                </div>
                            </AppLink>

                            <AppLink href={urls['digital-ocean']} class="{card} dark:bg-white/[0.05]">
                                <div class="flex items-start">
                                    <!-- components/digital-ocean-icon.blade.php -->
                                    <svg class="size-8 shrink-0" fill="#0080FF" role="img" viewBox="0 0 24 24"
                                        xmlns="http://www.w3.org/2000/svg">
                                        <title>DigitalOcean</title>
                                        <path
                                            d="M12.04 0C5.408-.02.005 5.37.005 11.992h4.638c0-4.923 4.882-8.731 10.064-6.855a6.95 6.95 0 014.147 4.148c1.889 5.177-1.924 10.055-6.84 10.064v-4.61H7.391v4.623h4.61V24c7.86 0 13.967-7.588 11.397-15.83-1.115-3.59-3.985-6.446-7.575-7.575A12.8 12.8 0 0012.039 0zM7.39 19.362H3.828v3.564H7.39zm-3.563 0v-2.978H.85v2.978z" />
                                    </svg>
                                </div>
                                <div class="mt-auto pt-5">
                                    <h3 class="text-[13px]! font-semibold! text-black dark:text-fg">DigitalOcean</h3>
                                    <p class="mt-1 text-[11px] leading-4 text-neutral-500 dark:text-fg-faint">
                                        Provision a new Droplet.
                                    </p>
                                </div>
                            </AppLink>

                            <AppLink href={urls.hostinger} class="{card} dark:bg-white/[0.025]">
                                <div class="flex items-start">
                                    <!-- components/hostinger-icon.blade.php -->
                                    <svg class="size-8 text-[#673de6]" viewBox="0 0 26 30" fill="none" xmlns="http://www.w3.org/2000/svg" role="img"
                                        aria-label="Hostinger">
                                        <title>Hostinger</title>
                                        <path fill-rule="evenodd" clip-rule="evenodd"
                                            d="M0.000249566 14.046V0.000497794L6.99464 3.78046V10.1086L16.2538 10.1132L23.3617 14.046H0.000249566ZM18.1472 8.95059V0L25.3302 3.68591V13.1797L18.1472 8.95059ZM18.1472 26.1177V19.8441L8.81663 19.8376C8.82534 19.8793 1.59081 15.8418 1.59081 15.8418L25.3302 15.9547V30L18.1472 26.1177ZM0 26.1177L0.000248849 16.9393L6.99464 21.0683V29.8033L0 26.1177Z"
                                            fill="currentColor" />
                                    </svg>
                                </div>
                                <div class="mt-auto pt-5">
                                    <h3 class="text-[13px]! font-semibold! text-black dark:text-fg">Hostinger</h3>
                                    <p class="mt-1 text-[11px] leading-4 text-neutral-500 dark:text-fg-faint">
                                        Purchase and provision a new VPS.
                                    </p>
                                </div>
                            </AppLink>
                        </div>
                    </SettingsSection>
                {/if}
            </div>
        {:else}
            <div class="application-settings-form">
                {#if limitReached}
                    <div class="w-full">
                        <LimitReached {subscriptionUrl} />
                    </div>
                {:else if manual}
                    <ManualForm {manual} />
                {:else if cloud}
                    <div class="w-full">
                        {#if !cloud.form}
                            <TokenPicker provider={cloud.provider} providerLabel={cloud.providerLabel} tokens={cloud.tokens}
                                teamId={cloud.teamId} tokenStoreUrl={cloud.tokenStoreUrl} />
                        {:else}
                            {#key cloud.form.urls.data}
                                {#if cloud.type === 'hetzner'}
                                    <HetznerForm form={cloud.form} teamId={cloud.teamId} selectAnotherTokenUrl={cloud.selectAnotherTokenUrl} />
                                {:else if cloud.type === 'vultr'}
                                    <VultrForm form={cloud.form} teamId={cloud.teamId} selectAnotherTokenUrl={cloud.selectAnotherTokenUrl} />
                                {:else if cloud.type === 'digital-ocean'}
                                    <DigitalOceanForm form={cloud.form} teamId={cloud.teamId} selectAnotherTokenUrl={cloud.selectAnotherTokenUrl} />
                                {:else}
                                    <HostingerForm form={cloud.form} teamId={cloud.teamId} selectAnotherTokenUrl={cloud.selectAnotherTokenUrl} />
                                {/if}
                            {/key}
                        {/if}
                    </div>
                {/if}
            </div>
        {/if}
    </div>
</div>
