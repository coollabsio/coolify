<?php

namespace App\Actions\Team;

use App\Models\Team;
use App\Models\User;
use App\Support\ValidationPatterns;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves Team > General. The Livewire team page (Livewire\Team\Index) and its Svelte version
 * (Web\Team\TeamController) validate the input with rules(), messages(), and ATTRIBUTES, authorize `update` on
 * the team, and then call this action.
 */
class UpdateTeamSettings
{
    use AsAction;

    public const ATTRIBUTES = [
        'name' => 'name',
        'description' => 'description',
    ];

    public const TWO_FACTOR_REQUIRED_MESSAGE = 'Enable two-factor authentication on your profile before you require it for the team.';

    /**
     * @return array<string, mixed>
     */
    public static function rules(): array
    {
        return [
            'name' => ValidationPatterns::nameRules(),
            'description' => ValidationPatterns::descriptionRules(),
            'is_mcp_server_enabled' => 'boolean',
            'is_build_server_fallback_enabled' => 'boolean',
            'is_two_factor_required' => 'boolean',
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return array_merge(
            ValidationPatterns::combinedMessages(),
            [
                'name.required' => 'The Name field is required.',
            ]
        );
    }

    /**
     * A user without 2FA cannot require it for the team: returns TWO_FACTOR_REQUIRED_MESSAGE and saves nothing.
     * Returns null when the team was saved.
     *
     * @param  array{name: string, description: ?string, is_mcp_server_enabled: bool, is_build_server_fallback_enabled: bool, is_two_factor_required: bool}  $settings
     */
    public function handle(Team $team, User $user, array $settings): ?string
    {
        if ($settings['is_two_factor_required'] && ! $team->is_two_factor_required && blank($user->two_factor_confirmed_at)) {
            return self::TWO_FACTOR_REQUIRED_MESSAGE;
        }

        $team->name = $settings['name'];
        $team->description = $settings['description'];
        $team->is_mcp_server_enabled = $settings['is_mcp_server_enabled'];
        $team->is_build_server_fallback_enabled = $settings['is_build_server_fallback_enabled'];
        $team->is_two_factor_required = $settings['is_two_factor_required'];
        $team->save();
        refreshSession();

        return null;
    }
}
