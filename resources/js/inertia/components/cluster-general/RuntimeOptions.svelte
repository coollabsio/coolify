<script lang="ts" module>
    import type { FormValues } from './savedForm.svelte';

    export type RuntimeOptionsData = { values: FormValues; supported: boolean; proxyLabels: boolean };
</script>

<script lang="ts">
    // livewire/project/cluster-application/runtime-options.blade.php (App\Support\ClusterRuntimeOptions).
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import FormInput from './FormInput.svelte';
    import FormTextarea from './FormTextarea.svelte';
    import { SavedForm } from './savedForm.svelte';

    let { options, url, canUpdate }: { options: RuntimeOptionsData; url: string; canUpdate: boolean } = $props();

    const form = new SavedForm(untrack(() => options.values));
    $effect(() => {
        const next = options.values;
        untrack(() => form.follow(next));
    });
</script>

<SettingsSection id="cluster-application-runtime-options" title="Container options"
    helper="Extra container settings. Coolify checks them on save. The next deploy applies them.">
    <form onsubmit={(event) => { event.preventDefault(); form.save(url); }} class="application-settings-form flex flex-col gap-4">
        {#if !options.supported}
            <Callout type="warning" title="Upgrade Sentinel to use the new options">
                The options --init, --read-only, --pids-limit, --hostname, --entrypoint, --add-host, --cap-add,
                --cap-drop, --security-opt, --sysctl, and container labels need Sentinel with
                workload.runtime_options.v2 on every server of the application.
            </Callout>
        {/if}

        <FormInput {form} id="customDockerRunOptions" label="Custom Docker Options" disabled={!canUpdate}
            placeholder="--cap-add NET_BIND_SERVICE --init --ulimit nofile=65536:65536"
            helper="Supported: --shm-size, --ulimit, --tmpfs, -i, -t, --init, --read-only, --pids-limit, --hostname, --entrypoint, --add-host, --cap-drop, --security-opt no-new-privileges, --gpus, --cap-add and --sysctl from an allow list. NET_ADMIN, NET_RAW, SYS_PTRACE, SYS_NICE, SYS_RESOURCE, IPC_LOCK, net.ipv4.ip_forward, and the forwarding sysctls of an interface need a team admin. --privileged, --device, --ip, --dns, and --runtime are refused." />

        <FormTextarea {form} id="customLabels" label="Container labels" rows={4} monospace disabled={!canUpdate}
            placeholder="com.example.team=web"
            helper="One key=value on each line, at most 64. Keys that start with coolify., io.containers., or io.podman. are refused." />
        {#if options.proxyLabels}
            <Callout type="info" title="Proxy labels are not used">
                Ingress on servers of a cluster reads the domains from Coolify, not from Traefik or Caddy labels. Set the domains and the proxy options on the Domains page.
            </Callout>
        {/if}

        <div class="flex flex-col gap-3">
            <Checkbox id="gpuEnabled" label="GPU" disabled={!canUpdate}
                bind:checked={() => form.values.gpuEnabled === true, (checked) => (form.values.gpuEnabled = checked)}
                helper="An NVIDIA GPU through CDI. Each server of the application must allow GPU workloads, which a team admin turns on on the server page. A GPU application stops its old container before the new one starts." />
            {#if form.values.gpuEnabled}
                <div class="grid gap-4 lg:grid-cols-2">
                    <FormInput {form} id="gpuCount" label="Count" placeholder="all" disabled={!canUpdate}
                        helper="A number or all. Coolify uses the first GPUs of each server." />
                    <FormInput {form} id="gpuDeviceIds" label="Device IDs" placeholder="0,1" disabled={!canUpdate}
                        helper="GPU indexes or UUIDs, separated by commas. They replace the count." />
                </div>
            {/if}
        </div>

        <div class="grid gap-4 lg:grid-cols-2">
            <FormTextarea {form} id="preDeploymentCommand" label="Pre-deployment command" rows={2} monospace disabled={!canUpdate}
                placeholder="php artisan migrate --force"
                helper="Runs with sh -c in the running container of the old revision, before the new containers start. It runs the code of the old revision. A failure stops the deploy. Without a running container, it is skipped." />
            <FormTextarea {form} id="postDeploymentCommand" label="Post-deployment command" rows={2} monospace disabled={!canUpdate}
                placeholder="php artisan cache:clear"
                helper="Runs with sh -c in the new container after every server deployed. A failure is a warning in the deployment log." />
        </div>
        <FormInput {form} type="number" id="deploymentCommandTimeout" label="Command timeout (seconds)" min="1" max="3600"
            disabled={!canUpdate} helper="1 to 3600 seconds, for each command." />

        {#if canUpdate}
            <div class="flex justify-end">
                <Button type="submit" isHighlighted loading={form.saving}>Save</Button>
            </div>
        {/if}
    </form>
</SettingsSection>
