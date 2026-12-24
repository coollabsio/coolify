<?php

namespace App\Actions\Application;

use App\Models\Application;
use App\Models\ServerSetting;
use Illuminate\Validation\Rule;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the Traefik certificate resolver of an application: the server setting, none, or a custom resolver. Used by
 * Livewire Project\Application\IngressOptions and the Svelte section (Sections\Domains\IngressOptionsController). The caller
 * authorizes `update` and validates with rules(), messages(), and attributes().
 */
class SaveApplicationCertificateResolver
{
    use AsAction;

    /**
     * @return array<string, mixed>
     */
    public static function rules(): array
    {
        return [
            'certificateResolverMode' => ['required', Rule::in(['server', 'none', 'custom'])],
            'certificateResolverName' => [
                'exclude_unless:certificateResolverMode,custom',
                'required',
                'string',
                'max:255',
                'regex:'.ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_PATTERN,
                Rule::notIn([ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE]),
            ],
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return [
            'certificateResolverName.regex' => 'The resolver name may only contain letters, numbers, hyphens, and underscores.',
            'certificateResolverName.not_in' => 'Choose "None" instead of a custom resolver named "none".',
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function attributes(): array
    {
        return ['certificateResolverName' => 'resolver name'];
    }

    public function handle(Application $application, string $mode, ?string $name): void
    {
        $application->settings->traefik_certificate_resolver = match ($mode) {
            'none' => ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE,
            'custom' => $name,
            default => null,
        };
        $changedFields = array_keys($application->settings->getDirty());
        $application->settings->save();
        SaveApplicationAdvancedSettings::audit($application, $changedFields);

        if (in_array('traefik_certificate_resolver', $changedFields, true)) {
            SaveApplicationAdvancedSettings::resetDefaultLabels($application);
        }
    }
}
