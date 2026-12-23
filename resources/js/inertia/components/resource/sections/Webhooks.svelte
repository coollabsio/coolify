<script lang="ts">
    // livewire/project/shared/webhooks.blade.php (Sections\WebhooksSection): the deploy webhook of a resource, and the
    // manual Git webhooks and their secrets of an application.
    import { untrack } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import CopyInput from '@/components/ui/CopyInput.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    type Provider = { key: string; name: string; description: string; url: string | null; property: string; secret: string | null };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            isApplication: boolean;
            deployWebhook: string;
            apiEnabled: boolean;
            isInstanceAdmin: boolean;
            advancedSettingsUrl: string;
            canUpdate?: boolean;
            mode?: 'manual' | 'gitlab-app' | 'managed';
            providers?: Provider[];
            gitlabAppWebhook?: string | null;
            gitWebhook?: string | null;
            sourceUrl?: string | null;
            urls?: { save: string; generate: string };
        };
    } = $props();

    const secretsOf = (providers: Provider[] = []): Record<string, string> =>
        Object.fromEntries(providers.map((provider) => [provider.property, provider.secret ?? '']));

    // svelte-ignore state_referenced_locally
    let secrets = $state<Record<string, string>>(secretsOf(sectionProps.providers));
    // svelte-ignore state_referenced_locally
    let saved = $state<Record<string, string>>(secretsOf(sectionProps.providers));
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);
    let generating = $state<string | null>(null);

    $effect.pre(() => {
        const next = sectionProps.providers;
        untrack(() => {
            secrets = secretsOf(next);
            saved = secretsOf(next);
        });
    });

    const dirty = $derived(Object.keys(saved).some((property) => (secrets[property] ?? '') !== (saved[property] ?? '')));

    async function save(): Promise<void> {
        if (!sectionProps.urls) {
            return;
        }
        saving = true;
        const result = await sectionRequest(sectionProps.urls.save, { ...secrets });
        saving = false;
        errors = result.errors;
    }

    async function generate(provider: Provider): Promise<void> {
        if (!sectionProps.urls) {
            return;
        }
        generating = provider.key;
        // Unsaved edits of the other secrets stay: only this field and its saved value change.
        const result = await sectionRequest<{ property: string; secret: string }>(sectionProps.urls.generate, { provider: provider.key }, { reload: [] });
        generating = null;
        if (result.ok && result.body) {
            secrets[result.body.property] = result.body.secret;
            saved[result.body.property] = result.body.secret;
        }
    }
</script>

{#snippet documentation()}
    <a class="button" href="https://coolify.io/docs/api-reference/authorization" target="_blank" rel="noopener noreferrer">
        Documentation
        <ExternalLink />
    </a>
{/snippet}

{#snippet apiDisabledCallout()}
    <!-- components/api-disabled-callout.blade.php -->
    {#if !sectionProps.apiEnabled}
        <Callout type="warning" title="API access is turned off" class="mb-4">
            Enable API access before external services can call the deploy webhook.
            {#if sectionProps.isInstanceAdmin}
                <div class="mt-2">
                    <AppLink href={sectionProps.advancedSettingsUrl} class="button">Enable API access</AppLink>
                </div>
            {:else}
                Ask an instance admin to enable API access.
            {/if}
        </Callout>
    {/if}
{/snippet}

{#snippet repositoryLink()}
    {#if sectionProps.gitWebhook}
        <a class="button" href={sectionProps.gitWebhook} target="_blank" rel="noopener noreferrer">
            Repository settings
            <ExternalLink />
        </a>
    {/if}
{/snippet}

{#snippet gitlabAppActions()}
    {#if sectionProps.sourceUrl}
        <AppLink class="button" href={sectionProps.sourceUrl}>Source settings</AppLink>
    {/if}
    {@render repositoryLink()}
{/snippet}

<div>
    {#if sectionProps.isApplication}
        <div class="flex flex-col gap-6">
            <SettingsSection id="deploy-webhook-section" title="Deploy webhook" actions={documentation}
                helper="Trigger a deployment from an external service. Requests must include a valid Coolify API authorization token.">
                {@render apiDisabledCallout()}
                <CopyInput label="Deploy webhook URL" text={sectionProps.deployWebhook ?? ''} />
            </SettingsSection>

            {#if sectionProps.mode === 'manual'}
                <form onsubmit={(event) => { event.preventDefault(); save(); }} class="application-settings-form flex flex-col">
                    <UnsavedBar {dirty} {saving} onsave={save} />
                    <SettingsSection id="manual-git-webhooks-section" title="Manual Git webhooks" actions={repositoryLink}
                        helper="Configure these endpoints when the repository is not connected through an official Git App." flush>
                        <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                            {#each sectionProps.providers ?? [] as provider (provider.key)}
                                <section class="px-4 py-5 first:pt-4 last:pb-4">
                                    <div class="mb-4">
                                        <h4 class="text-sm font-semibold text-black dark:text-fg">
                                            {provider.name}
                                        </h4>
                                        <p class="mt-1 text-[13px] leading-5 text-neutral-500 dark:text-fg-dim">
                                            {provider.description}
                                        </p>
                                    </div>
                                    <div class="grid gap-4 md:grid-cols-2">
                                        <CopyInput label="Webhook URL" text={provider.url ?? ''} />
                                        {#if sectionProps.canUpdate}
                                            <div class="flex items-end gap-2">
                                                <Input type="password" id={provider.property} label="Webhook secret"
                                                    helper={`Must exactly match the secret configured in ${provider.name}. New secrets need at least 16 characters. Secrets shorter than 32 characters are locked for a minute after 30 failed deliveries, also for valid deliveries. Leave empty to disable this webhook.`}
                                                    autocomplete="new-password" copyable
                                                    bind:value={secrets[provider.property]} error={errors[provider.property]}
                                                    dirty={(secrets[provider.property] ?? '') !== (saved[provider.property] ?? '')} />
                                                <Button loading={generating === provider.key} onclick={() => generate(provider)}
                                                    aria-label={`Generate ${provider.name} webhook secret`}>
                                                    Generate
                                                </Button>
                                            </div>
                                        {:else}
                                            <Input disabled label="Webhook secret" value="Hidden (only administrators can view)" />
                                        {/if}
                                    </div>
                                </section>
                            {/each}
                        </div>
                    </SettingsSection>
                </form>
            {:else if sectionProps.mode === 'gitlab-app'}
                <SettingsSection id="manual-git-webhooks-section" title="Manual Git webhooks" actions={gitlabAppActions}
                    helper="GitLab Apps cannot register repository webhooks, so add this webhook to the GitLab project yourself." flush>
                    <section class="px-4 py-5">
                        <div class="mb-4">
                            <h4 class="text-sm font-semibold text-black dark:text-fg">GitLab</h4>
                            <p class="mt-1 text-[13px] leading-5 text-neutral-500 dark:text-fg-dim">
                                Add this URL in the GitLab project under Settings → Webhooks. Set the Secret token to
                                the Webhook secret token from the source settings, and enable Push events and Merge
                                request events.
                            </p>
                        </div>
                        <CopyInput label="Webhook URL" text={sectionProps.gitlabAppWebhook ?? ''} />
                    </section>
                </SettingsSection>
            {:else}
                <SettingsSection id="manual-git-webhooks-section" title="Manual Git webhooks"
                    helper="Manual repository webhooks are only required when a repository is not connected through an official Git App.">
                    <Empty size="sm" title="Managed by your Git App"
                        description="This application uses an official Git App, so Coolify configures repository webhooks automatically."
                        iconName="notifications" />
                </SettingsSection>
            {/if}
        </div>
    {:else}
        <div class="application-settings-form">
            <SettingsSection title="Deploy webhook" actions={documentation}
                helper="Trigger an external deployment with a valid Coolify API authorization token.">
                {@render apiDisabledCallout()}
                <CopyInput label="Deploy webhook URL" text={sectionProps.deployWebhook ?? ''} />
            </SettingsSection>
        </div>
    {/if}
</div>
