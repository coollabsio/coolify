<?php

namespace App\Livewire\Settings;

use App\Actions\Settings\UpdateInstanceCustomTheme;
use App\Rules\ValidCustomTheme;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

/**
 * The default Custom theme of the instance. Users without their own theme choice see it.
 */
class CustomTheme extends Component
{
    use AuthorizesRequests;

    public ?string $customTheme = null;

    public function mount(): void
    {
        $this->authorize('view', instanceSettings());
        $this->customTheme = ValidCustomTheme::normalize(instanceSettings()->custom_theme);
    }

    /**
     * Saves the share code, or removes the default theme when the code is null.
     *
     * @return string|null The saved code.
     */
    public function saveCustomTheme(?string $code): ?string
    {
        $settings = instanceSettings();
        $this->authorize('update', $settings);

        $this->customTheme = UpdateInstanceCustomTheme::run($settings, $code);
        $this->dispatch('success', UpdateInstanceCustomTheme::successMessage($this->customTheme));

        return $this->customTheme;
    }

    public function render()
    {
        return view('livewire.settings.custom-theme');
    }
}
