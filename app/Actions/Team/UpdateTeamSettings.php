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

    /** The switches of the form. */
    public const TOGGLES = [
        'is_mcp_server_enabled',
        'is_build_server_fallback_enabled',
        'is_two_factor_required',
        'is_terminal_api_enabled',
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
            'is_terminal_api_enabled' => 'boolean',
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
     * With $loadedToggles (the switch values that the page loaded), a save writes only the switches that changed from
     * them, so a stale page cannot revert a switch that another administrator changed in the meantime. Without it,
     * the save writes every switch in $settings. A switch that is not in $settings keeps its saved value.
     *
     * @param  array{name: string, description: ?string, is_mcp_server_enabled: bool, is_build_server_fallback_enabled: bool, is_two_factor_required: bool, is_terminal_api_enabled?: bool}  $settings
     * @param  array<string, bool>|null  $loadedToggles
     */
    public function handle(Team $team, User $user, array $settings, ?array $loadedToggles = null): ?string
    {
        if ($settings['is_two_factor_required'] && ! ($loadedToggles['is_two_factor_required'] ?? false) && ! $team->is_two_factor_required && blank($user->two_factor_confirmed_at)) {
            return self::TWO_FACTOR_REQUIRED_MESSAGE;
        }

        $team->name = $settings['name'];
        $team->description = $settings['description'];
        foreach (self::TOGGLES as $toggle) {
            if (! array_key_exists($toggle, $settings)) {
                continue;
            }
            if ($loadedToggles === null || $settings[$toggle] !== ($loadedToggles[$toggle] ?? null)) {
                $team->{$toggle} = $settings[$toggle];
            }
        }
        $terminalApiChanged = $team->isDirty('is_terminal_api_enabled');
        $team->save();
        if ($terminalApiChanged) {
            auditLog('ui.team.terminal_api_updated', [
                'team_id' => $team->id,
                'is_terminal_api_enabled' => $team->is_terminal_api_enabled,
            ], 'warning');
        }
        refreshSession();

        return null;
    }
}
