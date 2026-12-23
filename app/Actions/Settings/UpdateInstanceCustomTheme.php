<?php

namespace App\Actions\Settings;

use App\Models\InstanceSettings;
use App\Rules\ValidCustomTheme;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the default Custom theme of the instance (Settings > Advanced > Default theme) for both interfaces.
 * The caller authorizes `update` on the instance settings.
 */
class UpdateInstanceCustomTheme
{
    use AsAction;

    /**
     * Saves the share code, or removes the default theme when the code is null.
     *
     * @return string|null The saved, normalized code.
     *
     * @throws ValidationException when the code is not four hex colors (field `custom_theme`)
     */
    public function handle(InstanceSettings $settings, ?string $code): ?string
    {
        Validator::make(['custom_theme' => $code], ['custom_theme' => ['nullable', new ValidCustomTheme]])->validate();

        $customTheme = ValidCustomTheme::normalize($code);
        $settings->update(['custom_theme' => $customTheme]);
        auditLog('ui.instance.settings.updated', [
            'team_id' => null,
            'resource' => 'instance',
            'section' => 'appearance',
            'changed_fields' => ['custom_theme'],
        ]);

        return $customTheme;
    }

    public static function successMessage(?string $customTheme): string
    {
        return $customTheme ? 'Default theme saved.' : 'Default theme removed.';
    }
}
