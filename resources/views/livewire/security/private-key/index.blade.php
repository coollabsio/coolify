<div>
    <x-slot:title>
        Keys & Tokens | Coolify
    </x-slot>

    <x-security.settings-layout>
        <x-application.settings-section title="Private keys"
            description="SSH keys used to connect servers and private repositories." flush>
        <x-slot:actions>
            @can('create', App\Models\PrivateKey::class)
                <x-modal-confirmation title="Confirm unused SSH Key Deletion?"
                    isErrorButton submitAction="cleanupUnusedKeys"
                    :actions="['All unused SSH keys (marked with unused) are permanently deleted.']"
                    :confirmWithText="false" :confirmWithPassword="false">
                    <x-slot:trigger>
                        <button type="button"
                            class="button button-error whitespace-nowrap">
                            <span class="max-sm:hidden">Delete unused keys</span>
                            <span class="sm:hidden">Delete unused</span>
                        </button>
                    </x-slot:trigger>
                </x-modal-confirmation>

                <div x-data="{ dropdownOpen: false }" class="relative"
                    @click.outside="dropdownOpen = false" @keydown.escape.window="dropdownOpen = false">
                    <button type="button" @click="dropdownOpen = !dropdownOpen"
                        class="button whitespace-nowrap button-highlighted"
                        aria-haspopup="menu" :aria-expanded="dropdownOpen">
                        <x-reicon name="plus" class="size-3.5" />
                        <span class="max-sm:hidden">New private key</span>
                        <span class="sm:hidden">New key</span>
                        <x-reicon name="chevron-down" class="size-3 opacity-55" />
                    </button>

                    <div x-cloak x-show="dropdownOpen" x-transition.origin.top.right role="menu"
                        class="listbox-panel left-auto! right-0! z-[90]! w-64! min-w-64!">
                        <button type="button" class="listbox-option justify-start! gap-2.5!"
                            wire:click="generatePrivateKey('ed25519')" @click="dropdownOpen = false"
                            role="menuitem">
                            <x-reicon name="keys" class="size-3.5 shrink-0 opacity-70" />
                            Generate ED25519
                        </button>
                        <button type="button" class="listbox-option justify-start! gap-2.5!"
                            wire:click="generatePrivateKey('rsa')" @click="dropdownOpen = false"
                            role="menuitem">
                            <x-reicon name="keys" class="size-3.5 shrink-0 opacity-70" />
                            Generate RSA
                        </button>
                        <button type="button" class="listbox-option justify-start! gap-2.5!"
                            wire:click="generatePrivateKey('mldsa44-ed25519')" @click="dropdownOpen = false"
                            role="menuitem">
                            <x-reicon name="keys" class="size-3.5 shrink-0 opacity-70" />
                            Generate ML-DSA
                            <span class="ml-auto text-xs text-neutral-500 dark:text-fg-dim">post quantum</span>
                        </button>
                        <x-modal-input title="Add Private Key Manually">
                            <x-slot:content>
                                <button type="button" @click="dropdownOpen = false"
                                    class="listbox-option justify-start! gap-2.5!" role="menuitem">
                                    <x-reicon name="plus" class="size-3.5 shrink-0 opacity-70" />
                                    Add manually
                                </button>
                            </x-slot:content>
                            <livewire:security.private-key.create :modal_mode="true" />
                        </x-modal-input>
                    </div>
                </div>
            @endcan
        </x-slot:actions>


    @if ($privateKeys->isEmpty())
        <x-empty title="No private keys yet"
            description="Generate or add an SSH key to connect Coolify to servers and private repositories."
            icon-name="keys" />
    @else
        <div>
            <div class="grid grid-cols-[minmax(0,1fr)_7rem_4.5rem] items-center gap-3 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[13px] font-medium text-neutral-500 sm:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_7rem_4.5rem] dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                <div class="pl-11">Private key</div>
                <div class="hidden sm:block">Description</div>
                <div class="text-center">Status</div>
                <div class="text-right">Actions</div>
            </div>
            @foreach ($privateKeys as $key)
                @can('view', $key)
                    <div wire:key="private-key-{{ $key->id }}"
                        class="border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                    <div
                        class="grid min-h-14 w-full grid-cols-[minmax(0,1fr)_7rem_4.5rem] items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-neutral-50 sm:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_7rem_4.5rem] dark:hover:bg-white/[0.025]"
                    >
                        <div class="flex min-w-0 items-center gap-3">
                            <div
                                class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                <x-reicon name="keys" class="size-4" />
                            </div>
                            <div class="flex min-w-0 flex-1 items-center gap-2">
                                <h3 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">
                                    {{ data_get($key, 'name') }}
                                </h3>
                                @if ($key->isWeak())
                                    <button type="button" class="shrink-0"
                                        title="{{ $key->isOnlyGithubAppKey() ? 'Weak key. GitHub makes GitHub App keys only as RSA 2048 keys. This causes no problem at the moment: Coolify uses this key only to sign GitHub API tokens, not for SSH.' : 'Weak key. Open it and rotate it to a new Ed25519 key.' }}"
                                        @click="$dispatch('open-private-key-editor', { name: @js($key->name), description: @js($key->description ?? '') })"
                                        wire:click="openEditor('{{ $key->uuid }}')">
                                        <x-status-badge size="sm" label="Weak key" type="warning" />
                                    </button>
                                @endif
                            </div>
                        </div>
                        <p class="hidden truncate text-[12px] text-neutral-500 sm:block dark:text-fg-dim">
                            {{ $key->description ?: '-' }}
                        </p>
                        <div class="flex justify-center">
                            @if ($key->isInUse())
                                <x-status-badge label="In use" type="success" />
                            @else
                                <x-status-badge label="Unused" type="warning" />
                            @endif
                        </div>
                        <div class="flex justify-end">
                            <button type="button" class="icon-button" title="Edit private key"
                                aria-label="Edit {{ $key->name }}"
                                @click="$dispatch('open-private-key-editor', { name: @js($key->name), description: @js($key->description ?? '') })"
                                wire:click="openEditor('{{ $key->uuid }}')">
                                <x-reicon name="settings" class="size-3.5" />
                            </button>
                        </div>
                    </div>
                    </div>
                @else
                    <div class="grid min-h-14 cursor-not-allowed grid-cols-[minmax(0,1fr)_7rem_4.5rem] items-center gap-3 border-b border-neutral-200 px-4 py-2.5 opacity-65 last:border-b-0 sm:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_7rem_4.5rem] dark:border-white/[0.07]"
                        title="You do not have permission to view this private key">
                        <div class="flex items-start gap-3">
                            <div
                                class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-white text-neutral-400 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                                <x-reicon name="keys" class="size-4" />
                            </div>
                            <div class="min-w-0 flex-1">
                                <h3 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">
                                    {{ data_get($key, 'name') }}
                                </h3>
                            </div>
                        </div>
                        <p class="hidden truncate text-[12px] text-neutral-500 sm:block dark:text-fg-dim">{{ $key->description ?: '-' }}</p>
                        <div class="flex flex-wrap justify-center gap-2">
                            <x-status-badge label="View only" type="neutral" />
                            @if (!$key->isInUse())
                                <x-status-badge label="Unused" type="warning" />
                            @endif
                        </div>
                        <span class="size-7"></span>
                    </div>
                @endcan
            @endforeach
        </div>
    @endif

    <x-modal-input title="Edit Private Key" :wireIgnore="false" :contentClicks="false"
        @open-private-key-editor.window="modalOpen=true">
        <x-slot:content><span class="hidden" aria-hidden="true"></span></x-slot:content>
        {{-- Own state: the modal content is teleported, so $refs of the modal root cannot reach these fields. --}}
        <div wire:loading.flex wire:target="openEditor" aria-label="Loading private key editor"
            class="w-full flex-col gap-4" x-data="{ name: '', description: '' }"
            @open-private-key-editor.window="name = $event.detail.name; description = $event.detail.description">
            <div class="grid gap-4 lg:grid-cols-2">
                <x-forms.input label="Name" required x-bind:value="name" />
                <x-forms.input label="Description" x-bind:value="description" />
                <div class="lg:col-span-2">
                    <x-forms.input label="Public key" loading
                        helper="Copy this value to ~/.ssh/authorized_keys on the target server." />
                </div>
                <div class="lg:col-span-2">
                    <div class="mb-1.5 flex items-center justify-between gap-3">
                        <label class="text-[13px] font-medium">Private key <span class="text-helper">*</span></label>
                        <span class="text-[11px] font-medium text-neutral-400 dark:text-fg-faint">Edit key</span>
                    </div>
                    <x-forms.input loading :allowToPeak="false" />
                </div>
            </div>
            <div class="flex items-center justify-between gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                <x-forms.button disabled isError>Delete</x-forms.button>
                <x-forms.button disabled isHighlighted>Save changes</x-forms.button>
            </div>
        </div>
        @if ($selectedPrivateKeyUuid)
            <div wire:loading.remove wire:target="openEditor">
                <livewire:security.private-key.show :private_key_uuid="$selectedPrivateKeyUuid"
                    :key="'private-key-editor-'.$selectedPrivateKeyUuid" />
            </div>
        @endif
    </x-modal-input>
        </x-application.settings-section>

    </x-security.settings-layout>
</div>
