<script lang="ts" module>
    export type SourceProvider = 'github' | 'gitlab' | 'gitea';

    export type SourceFormValues = {
        name: string;
        organization: string | null;
        group_name: string | null;
        html_url: string;
        api_url: string;
        custom_user: string;
        custom_port: number | string;
        is_system_wide: boolean;
        use_for_pull_request_previews: boolean;
        use_for_github_deployments: boolean;
        use_for_github_runners: boolean;
    };

    export type CreateSourceFormProps = {
        url: string;
        /** @can('create', <model>): otherwise the form is a callout. */
        canCreate: boolean;
        /** The System wide checkbox (!isCloud(), and makeSystemWide for GitHub and GitLab). */
        showsSystemWide: boolean;
        /** The defaults of the Livewire properties (mount()); each form has its own fields. */
        values: Partial<SourceFormValues> & Pick<SourceFormValues, 'name' | 'html_url' | 'api_url'>;
        /** Gitea: the hosted instances that the Provider choice fills in. */
        hostedProviders?: Record<string, { html_url: string; api_url: string }>;
    };
</script>

<script lang="ts">
    // livewire/source/{github,gitlab,gitea}/create.blade.php (Livewire\Source\{Github,Gitlab,Gitea}\Create).
    import { router } from '@inertiajs/svelte';
    import { slide } from 'svelte/transition';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import { easeDefault, popover } from '@/lib/transitions';
    import { sendSourceAction } from './api';

    let { provider, teamId, form }: { provider: SourceProvider; teamId: number; form: CreateSourceFormProps } = $props();

    // svelte-ignore state_referenced_locally
    const values = $state<SourceFormValues>({
        organization: null,
        group_name: null,
        custom_user: 'git',
        custom_port: 22,
        is_system_wide: false,
        use_for_pull_request_previews: true,
        use_for_github_deployments: true,
        use_for_github_runners: false,
        ...form.values,
    });
    // The HTML and API URL that the server saw last (Livewire updatingHtmlUrl() compares with them).
    // svelte-ignore state_referenced_locally
    let previous = { html_url: form.values.html_url, api_url: form.values.api_url };
    let errors = $state<Record<string, string>>({});
    let submitting = $state(false);
    let selfHostedOpen = $state(false);
    let giteaProvider = $state<string | number | null>('gitea.com');

    const name = $derived({ github: 'GitHub', gitlab: 'GitLab', gitea: 'Gitea / Forgejo' }[provider]);
    const runners = $derived(values.use_for_github_runners);

    // Gitea selectProvider(): a hosted instance fills in its URLs; Self-hosted opens the URL section (x-effect).
    function selectProvider(value: string | number | null): void {
        const hosted = form.hostedProviders?.[String(value)];
        if (value === 'self-hosted') {
            selfHostedOpen = true;
        }
        if (!hosted) {
            return;
        }
        values.html_url = hosted.html_url;
        values.api_url = hosted.api_url;
        values.custom_user = 'git';
        values.custom_port = 22;
        previous = { html_url: values.html_url, api_url: values.api_url };
    }

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (submitting) {
            return;
        }
        submitting = true;
        const answer = await sendSourceAction(form.url, { ...values, teamId, previous });
        submitting = false;
        if (!answer) {
            return;
        }
        const { body } = answer;
        if (typeof body.redirect === 'string') {
            router.visit(body.redirect);
            return;
        }
        if (body.errors) {
            errors = body.errors;
        }
        if (body.values && typeof body.values === 'object') {
            Object.assign(values, body.values as Partial<SourceFormValues>);
        }
        previous = { html_url: values.html_url, api_url: values.api_url };
    }
</script>

{#snippet systemWide(article: string)}
    <div>
        <div class="max-w-xs">
            <Checkbox id="is_system_wide" label="System wide" bind:checked={values.is_system_wide}
                helper="If checked, this {article} will be available for everyone in this Coolify instance." />
        </div>
        {#if values.is_system_wide}
            <div class="mt-3" in:popover={{ duration: 150, easing: easeDefault }} out:popover={{ duration: 75, easing: easeDefault }}>
                <Callout type="warning" title="Shared with every team">
                    System-wide {article}s are available to every team on this instance. Prefer team-specific apps when you need repository isolation.
                </Callout>
            </div>
        {/if}
    </div>
{/snippet}

{#snippet urlSection(title: string, htmlLabel: string, htmlHelper: string, apiHelper: string)}
    <div class="rounded-lg border border-neutral-200 dark:border-white/[0.08]">
        <button type="button" onclick={() => (selfHostedOpen = !selfHostedOpen)}
            class="flex w-full items-center justify-between px-3 py-2.5 text-left text-[12px] font-medium text-neutral-700 transition-colors hover:bg-neutral-50 dark:text-fg-dim dark:hover:bg-white/[0.03]">
            {title}
            <svg class={['size-3.5 transition-transform', selfHostedOpen && 'rotate-180']} viewBox="0 0 24 24"
                fill="none" stroke="currentColor" stroke-width="2">
                <polyline points="6 9 12 15 18 9"></polyline>
            </svg>
        </button>
        {#if selfHostedOpen}
            <div transition:slide={{ duration: 200 }} class="border-t border-neutral-200 px-3 py-3 dark:border-white/[0.08]">
                <div class="grid gap-4 sm:grid-cols-2">
                    <Input id="html_url" label={htmlLabel} required bind:value={values.html_url} error={errors.html_url}
                        helper={htmlHelper} />
                    <Input id="api_url" label="API URL" required bind:value={values.api_url} error={errors.api_url}
                        helper={apiHelper} />
                    <Input id="custom_user" label="Custom Git user" required bind:value={values.custom_user} error={errors.custom_user} />
                    <Input id="custom_port" type="number" label="Custom Git port" required bind:value={values.custom_port} error={errors.custom_port} />
                </div>
            </div>
        {/if}
    </div>
{/snippet}

{#if !form.canCreate}
    <Callout type="danger" title="Insufficient permissions">
        You don't have permission to create new {name} Apps. Contact your team administrator.
    </Callout>
{:else}
    <form onsubmit={submit} class="flex w-full flex-col gap-4">
        {#if provider === 'github'}
            <p class="text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                Connect a GitHub App for private repositories, webhooks, and commit / pull request deployments.
            </p>

            <div class="grid gap-4 sm:grid-cols-2">
                <Input id="name" label="Name" required bind:value={values.name} error={errors.name} />
                <Input id="organization" label="Organization" required={runners} bind:value={values.organization} error={errors.organization}
                    helper={runners
                        ? 'GitHub Actions runners are registered at organization level. Your GitHub user must be an owner or a GitHub App manager of the organization.'
                        : 'If empty, your GitHub user will be used. For an organization, your GitHub user must be an owner or a GitHub App manager of it. GitHub Actions runners need an organization.'}
                    placeholder={runners ? 'GitHub organization, for example coollabsio' : 'Personal account when empty'} />
            </div>

            {#if form.showsSystemWide}
                {@render systemWide('GitHub App')}
            {/if}

            <div>
                <p class="text-[12px] font-medium text-neutral-700 dark:text-fg-dim">Use this App for</p>
                <p class="mt-1 text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                    Deploying applications from private repositories is always included. The choices below select the
                    permissions and webhook events on the next page.
                </p>
                <div class="mt-2 flex max-w-xs flex-col gap-1">
                    <Checkbox id="use_for_pull_request_previews" label="Pull request previews" bind:checked={values.use_for_pull_request_previews}
                        helper="Deploys pull requests and posts deployment status on them." />
                    <Checkbox id="use_for_github_deployments" label="GitHub deployments" bind:checked={values.use_for_github_deployments}
                        helper="Shows each deployment and its status on GitHub." />
                    <Checkbox id="use_for_github_runners" label="GitHub Actions runners" bind:checked={values.use_for_github_runners}
                        helper="Runs workflow jobs on your servers. Needs an organization." />
                </div>
            </div>

            {@render urlSection('Self-hosted / Enterprise GitHub', 'HTML URL',
                'For GitHub Enterprise, enter your instance URL (e.g. https://github.example.com).',
                'Usually https://api.github.com or your Enterprise API base URL.')}
        {:else if provider === 'gitlab'}
            <p class="text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                Connect a GitLab OAuth application for private repositories, webhooks, and deployments.
            </p>

            <div class="grid gap-4 sm:grid-cols-2">
                <Input id="name" label="Name" required bind:value={values.name} error={errors.name} />
                <Input id="group_name" label="Group name" bind:value={values.group_name} error={errors.group_name}
                    helper="Optional. Comma-separated group names to filter repositories (e.g. myorg,myteam)."
                    placeholder="All accessible repositories when empty" />
            </div>

            {#if form.showsSystemWide}
                {@render systemWide('GitLab App')}
            {/if}

            {@render urlSection('Self-hosted GitLab', 'GitLab URL',
                'For self-hosted GitLab, enter your instance URL (e.g. https://gitlab.example.com).',
                'Usually your GitLab URL with /api/v4 appended.')}
        {:else}
            <p class="text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                Connect a Gitea or Forgejo OAuth2 application (Gitea.com, Codeberg, or your own instance) for private repositories, webhooks, and deployments.
            </p>

            <Listbox id="provider" label="Provider" bind:value={giteaProvider} onchange={selectProvider}
                options={[
                    { value: 'gitea.com', label: 'Gitea.com' },
                    { value: 'codeberg.org', label: 'Codeberg (Forgejo)' },
                    { value: 'self-hosted', label: 'Self-hosted Gitea or Forgejo' },
                ]}
                helper="Codeberg runs Forgejo. For your own Gitea or Forgejo instance, select Self-hosted and enter its URL below." />

            <div class="grid gap-4 sm:grid-cols-2">
                <Input id="name" label="Name" required bind:value={values.name} error={errors.name} />
                <Input id="organization" label="Organization" bind:value={values.organization} error={errors.organization}
                    helper="Optional. Comma-separated organization or user names to filter repositories (e.g. myorg,myuser)."
                    placeholder="All accessible repositories when empty" />
            </div>

            {#if form.showsSystemWide}
                {@render systemWide('Gitea / Forgejo App')}
            {/if}

            {@render urlSection('Self-hosted Gitea or Forgejo', 'Instance URL',
                'For self-hosted Gitea or Forgejo, enter your instance URL (e.g. https://git.example.com).',
                'Usually your instance URL with /api/v1 appended.')}
        {/if}

        <Button class="mt-1 w-full justify-center" type="submit" loading={submitting}>
            Continue
        </Button>
    </form>
{/if}
