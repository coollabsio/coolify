<script lang="ts">
    // livewire/project/application/scaling.blade.php (Livewire Project\Application\Scaling, Sections\ScalingSection):
    // the replicas and the load balancer, then the servers (livewire/project/shared/destination.blade.php, Servers.svelte).
    import { untrack } from 'svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import ExperimentalBadge from '@/components/ui/ExperimentalBadge.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import Servers from './Servers.svelte';
    import { configurationChangedReload, sectionRequest, type SectionResource } from '../section';

    type ScalingForm = {
        replicas: number | string;
        loadBalancerStrategy: string;
        isStickySessionEnabled: boolean;
        stickySessionCookieName: string;
        stickySessionMaxAge: number | string | null;
    };

    type ScalingProps = {
        canUpdate: boolean;
        isCompose: boolean;
        replicas: number;
        maxReplicas: number;
        hasPersistentStorages: boolean;
        clientIpStrategy: string;
        form: ScalingForm;
        unavailableReason: string | null;
        loadBalancerUnavailableReason: string | null;
        strategies: ListboxOption[];
        supportsStickySessionMaxAge: boolean;
        minStickySessionMaxAge: number;
        maxStickySessionMaxAge: number;
        url: string;
    };

    let { resource, sectionProps }: {
        resource: SectionResource;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any
        sectionProps: { scaling: ScalingProps; servers: any };
    } = $props();

    const scaling = $derived(sectionProps.scaling);
    // svelte-ignore state_referenced_locally
    let form = $state<ScalingForm>({ ...sectionProps.scaling.form });
    // svelte-ignore state_referenced_locally
    let synced = $state<ScalingForm>({ ...sectionProps.scaling.form });
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);

    // The form follows the saved values after each reload (Livewire keeps its properties; they match after a save).
    // svelte-ignore state_referenced_locally
    let lastForm = sectionProps.scaling.form;
    $effect.pre(() => {
        const next = sectionProps.scaling.form;
        if (next === lastForm) {
            return;
        }
        lastForm = next;
        untrack(() => {
            if (!dirty) {
                form = { ...next };
            }
            synced = { ...next };
        });
    });

    const dirty = $derived((Object.keys(form) as (keyof ScalingForm)[]).some((field) => String(form[field] ?? '') !== String(synced[field] ?? '')));
    const hasReplicas = $derived(Number(form.replicas) >= 2);
    const usesClientIp = $derived(form.loadBalancerStrategy === scaling.clientIpStrategy);
    const replicasDisabled = $derived(!scaling.canUpdate || (!!scaling.unavailableReason && scaling.replicas <= 1));

    const stickySessionOptions: ListboxOption[] = [
        { value: 'false', label: 'Disabled', description: 'The strategy picks the replica of each request' },
        { value: 'true', label: 'Enabled', description: 'A cookie keeps a visitor on one replica' },
    ];

    async function submit(): Promise<void> {
        saving = true;
        const result = await sectionRequest(scaling.url, { ...form }, { reload: configurationChangedReload });
        saving = false;
        errors = result.errors;
        if (result.ok) {
            form = { ...form, replicas: Number(form.replicas) };
            synced = { ...form };
        }
    }
</script>

<div>
    <form class="application-settings-form mb-6 flex flex-col gap-6" onsubmit={(event) => { event.preventDefault(); void submit(); }}>
        <UnsavedBar dirty={dirty && scaling.canUpdate} {saving} onsave={() => void submit()} onreset={() => (form = { ...synced })} />

        <SettingsSection id="replicas-section" title="Replicas"
            helper="Run more than one container of this application on one server. The proxy balances the traffic between them.">
            {#snippet actions()}
                <ExperimentalBadge />
            {/snippet}

            {#if scaling.isCompose}
                <p class="text-[13px] text-neutral-500 dark:text-fg-dim">{scaling.unavailableReason}</p>
            {:else}
                {#if scaling.unavailableReason}
                    <Callout type={scaling.replicas > 1 ? 'warning' : 'info'} title="Replicas are unavailable" class="mb-4">
                        {scaling.unavailableReason}
                        {#if scaling.replicas > 1}
                            Only one container runs. Set the replicas to 1.
                        {/if}
                    </Callout>
                {:else if scaling.hasPersistentStorages}
                    <Callout type="warning" title="Replicas share persistent storage" class="mb-4">
                        All replicas use the same volumes. Make sure that your application supports this.
                    </Callout>
                {/if}

                <div class="grid gap-4 lg:grid-cols-2">
                    <Input id="replicas" type="number" min="1" max={String(scaling.maxReplicas)} required label="Replicas"
                        bind:value={form.replicas} disabled={replicasDisabled} error={errors.replicas} />
                </div>
                <p class="mt-3 text-[13px] text-neutral-500 dark:text-fg-dim">
                    Replicas run on one server. To use several servers instead, add them below and put your own load
                    balancer in front of them.
                </p>
            {/if}
        </SettingsSection>

        {#if !scaling.isCompose}
            <SettingsSection id="load-balancer-section" title="Load balancer"
                helper="How the proxy shares the requests between the replicas.">
                {#if scaling.loadBalancerUnavailableReason}
                    <Callout type="info" title="Load balancer is unavailable">{scaling.loadBalancerUnavailableReason}</Callout>
                {:else}
                    <div class="flex flex-col gap-4">
                        {#if !hasReplicas}
                            <Callout type="info" title="Load balancer needs replicas">
                                Set more than one replica to choose how the proxy shares the requests between them.
                            </Callout>
                        {/if}
                        <fieldset disabled={!hasReplicas} class="flex min-w-0 flex-col gap-4">
                            <div class="grid items-end gap-4 lg:grid-cols-2">
                                <Listbox id="loadBalancerStrategy" label="Strategy" options={scaling.strategies}
                                    bind:value={form.loadBalancerStrategy} disabled={!scaling.canUpdate || !hasReplicas} error={errors.loadBalancerStrategy} />
                                {#if !usesClientIp}
                                    <div>
                                        <Listbox id="isStickySessionEnabled" label="Sticky sessions" options={stickySessionOptions}
                                            helper="The proxy sets a cookie, so that the requests of one visitor go to the same replica. Use it when a replica keeps sessions in its memory."
                                            bind:value={() => String(form.isStickySessionEnabled), (value) => (form.isStickySessionEnabled = value === 'true')}
                                            disabled={!scaling.canUpdate || !hasReplicas} />
                                    </div>
                                {:else}
                                    <p class="flex min-h-9 items-center text-[13px] text-neutral-500 dark:text-fg-dim">
                                        Client IP already keeps each visitor on one replica.
                                    </p>
                                {/if}
                            </div>
                            {#if form.isStickySessionEnabled && !usesClientIp}
                                <div class="grid gap-4 lg:grid-cols-2">
                                    <Input id="stickySessionCookieName" label="Cookie name" placeholder="Generated when you save"
                                        helper="Lowercase letters, digits, - and _, starting with a letter. Empty generates a random name."
                                        bind:value={form.stickySessionCookieName} disabled={!scaling.canUpdate || !hasReplicas} error={errors.stickySessionCookieName} />
                                    <Input id="stickySessionMaxAge" type="number" min={scaling.minStickySessionMaxAge} max={scaling.maxStickySessionMaxAge}
                                        label="Max age (seconds)" placeholder="Until the browser closes"
                                        bind:value={form.stickySessionMaxAge} disabled={!scaling.canUpdate || !hasReplicas || !scaling.supportsStickySessionMaxAge}
                                        error={errors.stickySessionMaxAge}
                                        helper={scaling.supportsStickySessionMaxAge ? 'How long the browser keeps the cookie. Empty keeps it until the browser closes.' : 'The proxy of this server keeps the cookie until the browser closes. Traefik 3.0 or the current Caddy proxy can keep it longer.'} />
                                </div>
                            {/if}
                        </fieldset>
                    </div>
                {/if}
            </SettingsSection>
        {/if}
    </form>

    <Servers {resource} sectionProps={sectionProps.servers} />
</div>
