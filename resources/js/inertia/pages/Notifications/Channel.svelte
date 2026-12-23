<script lang="ts" module>
    type Form = Record<string, string | number | boolean | null>;
    type Field = {
        property: string;
        label: string;
        helper: string;
        wide: boolean;
        autocomplete: 'new-password' | null;
        type: 'text' | 'password';
        placeholder: string | null;
        /** Required while the channel is on. */
        required: boolean;
        /** Required in the browser also while the channel is off (Ntfy). */
        alwaysRequired: boolean;
    };
    type PageProps = { form: Form };

    const RESPONSE_PROPS = ['form', 'eventGroups', 'canUpdate', 'canSendTest'];
</script>

<script lang="ts">
    // livewire/notifications/{discord,telegram,slack,pushover,ntfy,gotify,webhook}.blade.php with
    // components/notification/{channel-actions,event-grid}.blade.php. Web\Notifications\ChannelController answers each
    // request with the page; its `form` prop is the form after the request, like the Livewire properties.
    import { router } from '@inertiajs/svelte';
    import type { Page } from '@inertiajs/core';
    import EventMultiselect, { type NotificationEventGroup } from '@/components/notifications/EventMultiselect.svelte';
    import NotificationsLayout, { type SearchItem } from '@/components/notifications/NotificationsLayout.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

    let { channel, name, description, enabledProperty, fields, form, eventGroups, threadProperties, canUpdate, canSendTest, searchItems, urls }: {
        channel: string;
        name: string;
        description: string;
        enabledProperty: string;
        fields: Field[];
        form: Form;
        eventGroups: NotificationEventGroup[];
        /** Telegram: the topic ID property of each event. */
        threadProperties: Record<string, string>;
        canUpdate: boolean;
        canSendTest: boolean;
        searchItems: SearchItem[];
        urls: { save: string; enabled: string; event: string; test: string; ping: string | null };
    } = $props();

    // The form fields (Livewire properties) and the values that the server last received (wire:dirty).
    // svelte-ignore state_referenced_locally
    let values = $state<Form>({ ...form });
    // svelte-ignore state_referenced_locally
    let synced = $state<Form>({ ...form });
    // The Enable/Disable label switches at once (the Alpine `enabled` of channel-actions.blade.php).
    // svelte-ignore state_referenced_locally
    let enabledLabel = $state(Boolean(form[enabledProperty]));
    let saving = $state(false);

    const enabled = $derived(Boolean(synced[enabledProperty]));
    const isDirty = $derived(Object.keys(values).some((key) => (values[key] ?? '') !== (synced[key] ?? '')));
    const isThreaded = $derived(Object.keys(threadProperties).length > 0);
    const threadGroups = $derived(eventGroups
        .map((group) => ({ ...group, events: group.events.filter((event) => event.enabled) }))
        .filter((group) => group.events.length > 0));

    const pingOptions = [
        { value: 'true', label: 'Mention' },
        { value: 'false', label: 'Do not mention' },
    ];

    const ntfyAuthOptions = [
        { value: 'none', label: 'None' },
        { value: 'token', label: 'Access token' },
        { value: 'basic', label: 'Username and password' },
    ];

    // The "Message priority" section of livewire/notifications/ntfy.blade.php.
    const ntfyPriorityOptions = [
        { value: 1, label: '1 - Min' },
        { value: 2, label: '2 - Low' },
        { value: 3, label: '3 - Default' },
        { value: 4, label: '4 - High' },
        { value: 5, label: '5 - Urgent' },
    ];
    const ntfyPriorities = [
        { property: 'ntfyPrioritySuccessEvents', label: 'Success', helper: 'Successful deployments, backups, and cleanups, and reachable servers.' },
        { property: 'ntfyPriorityInfoEvents', label: 'Info', helper: 'General notices, server patches, and test notifications.' },
        { property: 'ntfyPriorityWarningEvents', label: 'Warning', helper: 'Container restarts, disk usage, SSL certificates, outdated Traefik, expiring API tokens, and backups with warnings.' },
        { property: 'ntfyPriorityErrorEvents', label: 'Error', helper: 'Failed deployments, backups, and tasks, stopped resources, unreachable servers, and reached restart limits.' },
    ];

    /**
     * Each Livewire request sends the deferred fields, so afterwards nothing is dirty, also after a failed action.
     * The answer carries the form after the request.
     */
    function post(url: string, extra: Record<string, unknown> = {}): Promise<void> {
        return new Promise((resolve) => {
            router.post(url, { ...values, ...extra } as never, {
                preserveScroll: true,
                preserveState: true,
                // Only the props of the page: the shell (sidebar) of a POST URL would not mark this page active.
                only: RESPONSE_PROPS,
                onSuccess: (page: Page) => {
                    const next = (page.props as unknown as PageProps).form;
                    values = { ...next };
                    synced = { ...next };
                    enabledLabel = Boolean(next[enabledProperty]);
                },
                onFinish: () => resolve(),
            });
        });
    }

    async function submit(event?: SubmitEvent): Promise<void> {
        event?.preventDefault();
        saving = true;
        await post(urls.save);
        saving = false;
    }

    /** channel-actions.blade.php: enabling first checks the required fields in the browser. */
    function toggleEnabled(event: MouseEvent): void {
        const formElement = (event.currentTarget as HTMLElement).closest('form');
        if (!enabledLabel && formElement && !formElement.reportValidity()) {
            return;
        }
        enabledLabel = !enabledLabel;
        values[enabledProperty] = enabledLabel;
        void post(urls.enabled);
    }

    function sendTest(event: MouseEvent): void {
        const formElement = (event.currentTarget as HTMLElement).closest('form');
        if (!formElement || formElement.reportValidity()) {
            void post(urls.test);
        }
    }

    function togglePing(value: ListboxValue): Promise<void> | void {
        values.discordPingEnabled = value === 'true';
        if (urls.ping) {
            return post(urls.ping);
        }
    }

    /** The value of a text field (the form has text fields and switches). */
    function text(property: string): string | null {
        const value = values[property];

        return typeof value === 'string' ? value : null;
    }

    function toggleEvent(property: string): void {
        void post(urls.event, { property });
    }
</script>

<NotificationsLayout {searchItems}>
    <div class="application-settings-form flex flex-col gap-6">
        <form onsubmit={submit} class={[channel === 'ntfy' && 'flex flex-col gap-6']}>
            <UnsavedBar dirty={isDirty} {saving} onsave={() => submit()} />
            <SettingsSection title={name} {description}>
                {#snippet actions()}
                    <div class="flex items-center gap-2">
                        <Button disabled={!canUpdate} authDisabled={!canUpdate} class={[!enabledLabel && 'button-highlighted']}
                            onclick={toggleEnabled}>
                            <span>{enabledLabel ? 'Disable' : 'Enable'}</span>
                        </Button>
                        <Button disabled={!enabled || !canSendTest} authDisabled={!canSendTest} onclick={sendTest}>
                            <Reicon name="notifications" class="size-3.5" />
                            Send test
                        </Button>
                    </div>
                {/snippet}

                <div class="grid gap-4 lg:grid-cols-2">
                    {#if channel === 'discord'}
                        <Listbox id="discordPingEnabled" label="Critical event mention"
                            helper="Mention people in Discord when a critical event occurs." disabled={!canUpdate}
                            value={values.discordPingEnabled ? 'true' : 'false'} options={pingOptions} onchange={togglePing} />
                        {#if values.discordPingEnabled}
                            <Input id="discordPingText" label="Mention text" placeholder="@here" helper={pingTextHelper}
                                disabled={!canUpdate}
                                bind:value={() => text('discordPingText'), (next) => (values.discordPingText = next)}
                                dirty={(values.discordPingText ?? '') !== (synced.discordPingText ?? '')} />
                        {/if}
                    {/if}
                    {#each fields as field (field.property)}
                        {#if field.wide}
                            <div class="lg:col-span-2">
                                {@render secretInput(field)}
                            </div>
                        {:else}
                            {@render secretInput(field)}
                        {/if}
                    {/each}
                    {#if channel === 'ntfy'}
                        {#if canUpdate}
                            <Listbox id="ntfyAuthMethod" label="Authentication" value={text('ntfyAuthMethod')} options={ntfyAuthOptions}
                                onchange={(value) => { values.ntfyAuthMethod = String(value); }} />
                            {#if values.ntfyAuthMethod === 'token'}
                                <Input id="ntfyToken" type="password" autocomplete="new-password" label="Access token"
                                    helper="Create a token with ntfy token add, or in the ntfy web app."
                                    bind:value={() => text('ntfyToken'), (next) => (values.ntfyToken = next)}
                                    dirty={(values.ntfyToken ?? '') !== (synced.ntfyToken ?? '')} />
                            {:else if values.ntfyAuthMethod === 'basic'}
                                <Input id="ntfyUsername" autocomplete="off" label="Username"
                                    bind:value={() => text('ntfyUsername'), (next) => (values.ntfyUsername = next)}
                                    dirty={(values.ntfyUsername ?? '') !== (synced.ntfyUsername ?? '')} />
                                <Input id="ntfyPassword" type="password" autocomplete="new-password" label="Password"
                                    bind:value={() => text('ntfyPassword'), (next) => (values.ntfyPassword = next)}
                                    dirty={(values.ntfyPassword ?? '') !== (synced.ntfyPassword ?? '')} />
                            {/if}
                        {:else}
                            <Input disabled label="Credentials" value="Hidden (only admins can view)" />
                        {/if}
                    {/if}
                </div>
            </SettingsSection>

            {#if channel === 'ntfy'}
                <SettingsSection title="Message priority"
                    description="Priority controls sound and vibration on your devices. Set it for each kind of event.">
                    <div class="grid gap-4 lg:grid-cols-2">
                        {#each ntfyPriorities as priority (priority.property)}
                            <Listbox id={priority.property} label={priority.label} helper={priority.helper} disabled={!canUpdate}
                                value={Number(values[priority.property])} options={ntfyPriorityOptions}
                                onchange={(value) => { values[priority.property] = Number(value); }} />
                        {/each}
                    </div>
                </SettingsSection>
            {/if}
        </form>

        <!-- components/notification/event-grid.blade.php -->
        <div class="flex flex-col gap-6">
            <SettingsSection title="Notification events" description="Choose which events send a notification on this channel.">
                <div class="grid gap-4 lg:grid-cols-2">
                    {#each eventGroups as group (group.id)}
                        <div class="min-w-0">
                            <EventMultiselect id={group.id} label={group.label} events={group.events} disabled={!canUpdate}
                                ontoggle={toggleEvent} />
                        </div>
                    {/each}
                </div>
            </SettingsSection>

            {#if isThreaded}
                <SettingsSection title="Forum topics"
                    description="Optional. Route enabled events to a Telegram forum topic using its message thread ID. Leave blank to post in the main chat.">
                    {#if threadGroups.length === 0}
                        <p class="text-[13px] leading-relaxed text-neutral-500 dark:text-fg-dim">
                            Enable one or more events above to assign forum topic IDs.
                        </p>
                    {:else}
                        <div class="flex flex-col gap-5">
                            {#each threadGroups as group (group.id)}
                                <div class="min-w-0">
                                    <div class="mb-2 text-[11px] font-medium tracking-wide text-neutral-500 uppercase dark:text-fg-dim">
                                        {group.label}
                                    </div>
                                    <div class="divide-y divide-neutral-200 overflow-hidden rounded-xl border border-neutral-200 dark:divide-white/[0.06] dark:border-white/[0.08]">
                                        {#each group.events as event (event.key)}
                                            {@const property = threadProperties[event.key]}
                                            <div class="grid gap-2 px-3.5 py-3 sm:grid-cols-[minmax(0,1fr)_minmax(10rem,14rem)] sm:items-center sm:gap-4">
                                                <div class="min-w-0">
                                                    <div class="truncate text-[13px] font-medium text-black dark:text-fg">
                                                        {event.label}
                                                    </div>
                                                    <div class="text-[11px] text-neutral-500 dark:text-fg-dim">
                                                        Topic ID
                                                    </div>
                                                </div>
                                                <Input id={property} type="password" bind:value={() => text(property), (next) => (values[property] = next)}
                                                    dirty={(values[property] ?? '') !== (synced[property] ?? '')} disabled={!canUpdate}
                                                    placeholder="Optional" ariaLabel="{event.label} topic ID" />
                                            </div>
                                        {/each}
                                    </div>
                                </div>
                            {/each}
                        </div>
                    {/if}
                </SettingsSection>
            {/if}
        </div>
    </div>
</NotificationsLayout>

{#snippet secretInput(field: Field)}
    {#if canUpdate}
        <Input id={field.property} type={field.type} autocomplete={field.autocomplete ?? undefined}
            required={field.alwaysRequired || (field.required && enabled)} placeholder={field.placeholder}
            label={field.label} helper={field.helper} bind:value={() => text(field.property), (next) => (values[field.property] = next)}
            dirty={(values[field.property] ?? '') !== (synced[field.property] ?? '')} />
    {:else}
        <Input disabled label={field.label} value="Hidden (only admins can view)" />
    {/if}
{/snippet}

{#snippet pingTextHelper()}
    Text sent with critical events. Leave empty to use @here.<br><br>Examples: @everyone, &lt;@USER_ID&gt; (user), &lt;@&amp;ROLE_ID&gt; (role). You can add more mentions and text.
{/snippet}
