<div>
    <x-slot:title>Appearance | Coolify</x-slot>
    <x-theme-controls>
        {{-- The interface lives in a cookie (App\Support\UiStack::COOKIE), so the server opens the next full page load in it.
             Same section as resources/js/inertia/pages/Profile/Appearance.svelte. --}}
        <section class="application-settings-section" x-data="{
            current: @js($interface),
            saving: null,
            async choose(value) {
                if (value === this.current || this.saving) {
                    return;
                }
                this.saving = value;
                try {
                    const response = await fetch(@js(route('profile.appearance.interface', absolute: false)), {
                        method: 'POST',
                        headers: {
                            'Accept': 'application/json',
                            'Content-Type': 'application/json',
                            'X-CSRF-TOKEN': document.querySelector('meta[name=csrf-token]').getAttribute('content'),
                        },
                        body: JSON.stringify({ interface: value }),
                    });
                    if (!response.ok) {
                        throw new Error();
                    }
                    window.location.assign((await response.json()).redirect);
                } catch {
                    this.saving = null;
                    window.toast?.('Could not change the interface.', { type: 'danger' });
                }
            },
        }">
            <div class="application-settings-section-header">
                <div>
                    <h2>Interface</h2>
                    <p>Choose the interface of Coolify in this browser.</p>
                </div>
            </div>
            <div class="application-settings-section-body flex flex-col gap-3">
                <div class="grid gap-3 sm:grid-cols-2">
                    @foreach ([
                        ['value' => 'livewire', 'label' => 'Classic', 'description' => 'The interface that Coolify uses by default.', 'alpha' => false],
                        ['value' => 'svelte', 'label' => 'New', 'description' => 'The same Coolify, rewritten in Svelte to make it faster.', 'alpha' => true],
                    ] as $option)
                        <button type="button" @click="choose('{{ $option['value'] }}')" :disabled="saving !== null"
                            :aria-pressed="current === '{{ $option['value'] }}'"
                            class="group overflow-hidden rounded-[10px] border border-neutral-200 bg-white text-left transition-[border-color,box-shadow] hover:border-neutral-300 hover:shadow-sm disabled:cursor-wait dark:border-white/[0.07] dark:bg-white/[0.05] dark:hover:border-white/[0.12]"
                            :class="current === '{{ $option['value'] }}'
                                ? 'border-coollabs! bg-coollabs/[0.06]! ring-2 ring-coollabs/25 dark:border-brand-light! dark:bg-brand-light/[0.08]! dark:ring-brand-light/25'
                                : ''">
                            <div class="p-3">
                                <div class="flex items-center justify-between gap-2">
                                    <span class="flex items-center gap-1.5 text-sm font-semibold text-black dark:text-fg">
                                        {{ $option['label'] }}
                                        @if ($option['alpha'])
                                            <x-alpha-badge />
                                        @endif
                                    </span>
                                    <x-reicon name="check-circle" class="size-4 text-coollabs dark:text-brand-light"
                                        x-show="current === '{{ $option['value'] }}'" x-cloak />
                                </div>
                                <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">{{ $option['description'] }}</p>
                            </div>
                        </button>
                    @endforeach
                </div>
                <x-callout type="warning" title="The new interface is in alpha">
                    It has the same pages and functions as the classic interface, rewritten in Svelte for faster page loads and a smoother feel. Because it is new, some pages can still have bugs or small differences. Please
                    <a class="underline" href="https://github.com/coollabsio/coolify/issues" target="_blank" rel="noopener">report problems on GitHub</a>.
                    You can switch back here at any time.
                </x-callout>
            </div>
        </section>
    </x-theme-controls>
</div>
