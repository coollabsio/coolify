<script lang="ts">
    // livewire/node-cluster/sections/firewall.blade.php: the traffic map, the system rules, and the application rules.
    import ClusterLayout from '@/components/cluster/ClusterLayout.svelte';
    import FirewallCanvas from '@/components/cluster/FirewallCanvas.svelte';
    import type { ClusterPageProps } from '@/components/cluster/types';
    import { sectionRequest } from '@/components/resource/section';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import type { FirewallCanvasConfig, FirewallCanvasRule } from '../../../firewall-canvas.js';

    type Rule = { uuid: string; source: string; destination: string; protocol: string; port: number };
    type RuleAnswer = { rule?: FirewallCanvasRule | null; canvasRules?: FirewallCanvasRule[] | null };

    let { clusterLayout, canUpdate, actionUrl, data }: ClusterPageProps & {
        data: {
            canvas: FirewallCanvasConfig;
            systemRules: { name: string; traffic: string }[];
            sourceOptions: ListboxOption[];
            destinationOptions: ListboxOption[];
            rules: Rule[];
        };
    } = $props();

    let canvas = $state<FirewallCanvas>();
    let addOpen = $state(false);
    let adding = $state(false);
    let form = $state({ source: '', destination: '', protocol: 'tcp', port: 80 as number | string | null });
    let errors = $state<Record<string, string>>({});

    // An application does not need a rule to reach itself.
    const destinationOptions = $derived(data.destinationOptions.filter((option) => `workload:${option.value}` !== form.source));

    /** Sends a rule change. The map gets the new rules with the answer, because it does not follow the page props. */
    async function changeRules(path: string, payload: Record<string, unknown>, method: 'POST' | 'DELETE' = 'POST') {
        const result = await sectionRequest<RuleAnswer>(`${actionUrl}/firewall-rules${path}`, payload, { method, reload: ['data', 'clusterLayout'] });
        errors = result.errors;
        if (result.body?.canvasRules) {
            canvas?.replaceRules(result.body.canvasRules);
        }
        return result;
    }

    async function addRule(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        adding = true;
        const { body, ok } = await changeRules('', {
            firewallSourceUuid: form.source,
            firewallDestinationUuid: form.destination,
            firewallProtocol: form.protocol,
            firewallPort: form.port,
        });
        adding = false;
        if (ok && body?.rule) {
            form.source = '';
            form.destination = '';
            addOpen = false;
        }
    }

    async function removeRule(uuid: string): Promise<true> {
        await changeRules(`/${uuid}`, {}, 'DELETE');
        return true;
    }

    const wire = {
        async createFirewallRule(sourceType: string, sourceUuid: string, destinationUuid: string, protocol: string, port: number) {
            const { body, ok } = await changeRules('/canvas', { sourceType, sourceUuid, destinationUuid, protocol, port });
            return (ok && body?.rule) || null;
        },
        async removeFirewallRule(uuid: string) {
            await removeRule(uuid);
        },
    };

    const portLabel = (rule: Rule): string => (rule.protocol === 'icmp' ? '' : ` / ${rule.port}`);
    const ruleGridClasses = 'grid min-w-[480px] grid-cols-[minmax(0,1fr)_8rem_5rem] items-center gap-3 px-4';
</script>

{#snippet actions()}
    <ModalInput title="System rules" subtitle="Coolify adds these rules on every server so that the cluster can work. You cannot change them.">
        {#snippet content()}
            <button type="button" class="button">
                <Reicon name="shield-star" class="size-3.5" />
                System rules
            </button>
        {/snippet}
        <div class="overflow-x-auto rounded-md border border-neutral-200 dark:border-white/[0.08]">
            <div class="grid grid-cols-[minmax(0,1fr)_9rem] items-center gap-3 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                <div>Rule</div>
                <div>Traffic</div>
            </div>
            {#each data.systemRules as rule (rule.name)}
                <div class="grid min-h-11 grid-cols-[minmax(0,1fr)_9rem] items-center gap-3 border-b border-neutral-200 px-4 py-2 last:border-b-0 dark:border-white/[0.07]">
                    <div class="min-w-0 truncate text-[13px] font-medium text-black dark:text-fg">{rule.name}</div>
                    <div class="font-mono text-[12px] text-neutral-600 uppercase dark:text-fg-dim">{rule.traffic}</div>
                </div>
            {/each}
        </div>
    </ModalInput>
    {#if canUpdate && data.destinationOptions.length > 0}
        <ModalInput title="Add application rule" bind:open={addOpen}>
            {#snippet content()}
                <button type="button" class="button">
                    <Reicon name="plus" class="size-3.5" />
                    Add rule
                </button>
            {/snippet}
            <form onsubmit={addRule} class="flex flex-col gap-4">
                <Listbox id="firewallSourceUuid" label="Source" placeholder="Select a source" required portal options={data.sourceOptions} bind:value={form.source}
                    onchange={(source) => { if (source === `workload:${form.destination}`) { form.destination = ''; } }} error={errors.firewallSourceUuid} />
                <div>
                    <Listbox id="firewallDestinationUuid" label="Destination" placeholder="Select an application" required portal options={destinationOptions}
                        bind:value={form.destination} error={errors.firewallDestinationUuid} />
                </div>
                <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
                    <Listbox id="firewallProtocol" label="Protocol" required portal bind:value={form.protocol} error={errors.firewallProtocol}
                        options={[{ value: 'tcp', label: 'TCP' }, { value: 'udp', label: 'UDP' }, { value: 'icmp', label: 'ICMP' }]} />
                    {#if form.protocol !== 'icmp'}
                        <Input id="firewallPort" type="number" min="1" max="65535" label="Port" required bind:value={form.port} error={errors.firewallPort} />
                    {/if}
                </div>
                <div class="flex justify-end">
                    <Button type="submit" isHighlighted loading={adding}>Allow traffic</Button>
                </div>
            </form>
        </ModalInput>
    {/if}
{/snippet}

<ClusterLayout {clusterLayout} activeMenu="firewall">
    <SettingsSection id="node-cluster-traffic-map-section" title="Traffic map" flush
        helper="Servers allow only required cluster traffic by default. Applications reject mesh and external connections by default. Outbound internet access stays available.">
        <FirewallCanvas bind:this={canvas} config={data.canvas} {canUpdate} {wire} />
    </SettingsSection>

    <SettingsSection id="node-cluster-workload-rules-section" title="Application rules" flush {actions}
        helper="Allow traffic from a server or application to an application port inside the cluster.">
        {#if data.rules.length === 0}
            <div class="p-4">
                <Empty size="sm" title="No application rules" description="Traffic between applications in this cluster is blocked." iconName="shield-star" />
            </div>
        {:else}
            <div class="overflow-x-auto">
                <div class="{ruleGridClasses} border-b border-neutral-200 bg-neutral-50 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <div>Traffic</div>
                    <div>Protocol / port</div>
                    <div></div>
                </div>
                {#each data.rules as rule (rule.uuid)}
                    <div class="{ruleGridClasses} min-h-12 border-b border-neutral-200 py-2 text-[12px] last:border-b-0 dark:border-white/[0.07]">
                        <div class="min-w-0 truncate text-[13px] font-medium text-black dark:text-fg">{rule.source} → {rule.destination}</div>
                        <div class="font-mono text-[12px] text-neutral-600 uppercase dark:text-fg-dim">{rule.protocol}{portLabel(rule)}</div>
                        <div class="flex justify-end">
                            {#if canUpdate}
                                <ModalConfirmation class="!w-auto shrink-0" title="Remove application rule?" buttonTitle="Remove"
                                    actions={[`Traffic from ${rule.source} to ${rule.destination} on ${rule.protocol.toUpperCase()}${portLabel(rule)} is blocked again.`]}
                                    confirmWithText={false} confirmWithPassword={false} step2ButtonText="Remove rule" onsubmit={() => removeRule(rule.uuid)}>
                                    {#snippet trigger()}
                                        <button type="button" class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                            title="Remove rule" aria-label="Remove application rule">
                                            <Reicon name="trash" class="size-3.5" />
                                        </button>
                                    {/snippet}
                                </ModalConfirmation>
                            {/if}
                        </div>
                    </div>
                {/each}
            </div>
        {/if}
    </SettingsSection>
</ClusterLayout>
