/** A provider of LoginDockerRegistry::PROVIDERS (without the host pattern, which the server checks). */
export type RegistryProvider = {
    value: string;
    label: string;
    registry: string;
    username: string;
    placeholder: string;
    hint: string;
};

export type RegistryUser = { type: string; name: string; link: string | null };

/** A row of DockerRegistryLogins::rows(). */
export type RegistryRow = {
    registry: string;
    logged_in: boolean;
    source: string | null;
    username: string | null;
    used_by: RegistryUser[];
    /** LoginDockerRegistry::providerFor() of the registry. */
    provider: string;
};

/** The props of a registries card (DockerRegistriesController::card()). */
export type RegistryServer = {
    uuid: string;
    name: string;
    functional: boolean;
    href: string;
    urls: { rows: string; test: string; logout: string; login: string };
};

/** The window event after a login: the cards of these servers read their logins again (Livewire registryLoginsChanged). */
export const REGISTRY_LOGINS_CHANGED = 'registry-logins-changed';
