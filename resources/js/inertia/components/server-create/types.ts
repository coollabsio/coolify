import type { ListboxOption } from '@/components/ui/Listbox.svelte';
import type { PrivateKeyUrls } from './PrivateKeyCreateModal.svelte';

/** ServerCreateController::cloudProps()['form']: the server form of a selected token (step 2). */
export type CloudFormProps = {
    serverName: string;
    scanImages: 'on' | 'off';
    privateKeys: ListboxOption[];
    cloudInitScripts: { id: number; name: string }[];
    urls: PrivateKeyUrls & { data: string; store: string; cloudInitScript: string };
};

/** The shared props of the provider forms. */
export type ProviderFormProps = {
    form: CloudFormProps;
    teamId: number | null;
    selectAnotherTokenUrl: string;
};

// The provider API objects that the forms read (only the fields in use).
export type ApiRecord = Record<string, any>;
