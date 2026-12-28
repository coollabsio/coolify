import { onMount } from 'svelte';
import type { ListboxOption, ListboxValue } from '@/components/ui/Listbox.svelte';
import { requestCreate, withTeam } from './api';
import { emptyCloudInit, type CloudInitState } from './CloudInitFields.svelte';
import type { ProviderFormProps } from './types';

/** The state that the server forms of all cloud providers have: the loaded lists, the common fields, and the request. */
export class ProviderForm {
    loading = $state(true);
    loadError = $state<string | null>(null);
    submitting = $state(false);
    errors = $state<Record<string, string>>({});

    name = $state('');
    privateKeys = $state<ListboxOption[]>([]);
    privateKeyId = $state<ListboxValue>(null);
    /** Existing SSH keys of the provider account. */
    sshKeyIds = $state<ListboxValue>([]);
    cloudInit = $state<CloudInitState>(emptyCloudInit());
    scanImages = $state<ListboxValue>(null);
    /** The values that Livewire last received, for wire:dirty. */
    synced = $state({ name: '', cloudInit: emptyCloudInit() });

    #props: () => ProviderFormProps;

    /** Runs while the form component starts. `apply` gets the provider lists (wire:init); `loadFailure` is the error without a text from the server. */
    constructor(props: () => ProviderFormProps, apply: (data: never) => void, loadFailure: string) {
        const { form, teamId } = props();
        this.#props = props;
        this.name = form.serverName;
        this.privateKeys = form.privateKeys;
        this.privateKeyId = form.privateKeys[0]?.value ?? null;
        this.scanImages = form.scanImages;
        this.syncAll();

        // Once per mounted form: a reload of the page props must not load the lists again.
        onMount(() => {
            requestCreate<{ data?: unknown; error?: string }>(withTeam(form.urls.data, teamId)).then((answer) => {
                if (answer?.data) {
                    apply(answer.data as never);
                } else {
                    this.loadError = answer?.error ?? loadFailure;
                }
                this.loading = false;
            });
        });
    }

    syncAll = (): void => {
        this.synced = { name: this.name, cloudInit: { ...this.cloudInit } };
    };

    /** Creates the server with the common fields and the fields of the provider. */
    async submit(event: SubmitEvent, fields: Record<string, unknown>): Promise<void> {
        event.preventDefault();
        if (this.submitting) {
            return;
        }
        this.submitting = true;
        const { form, teamId } = this.#props();
        const answer = await requestCreate(form.urls.store, {
            data: {
                teamId,
                server_name: this.name,
                private_key_id: this.privateKeyId,
                scan_images: this.scanImages,
                ...fields,
            },
        });
        this.submitting = false;
        if (answer) {
            this.syncAll();
            this.errors = answer.errors ?? {};
        }
    }
}
