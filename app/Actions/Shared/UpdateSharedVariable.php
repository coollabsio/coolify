<?php

namespace App\Actions\Shared;

use App\Models\SharedEnvironmentVariable;
use App\Support\ValidationPatterns;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the edit dialog of a shared variable row, and locks a shared variable: the shared variable branch of
 * Livewire\Project\Shared\EnvironmentVariable\Show::submit() (syncData(true)) and Show::lock(), for
 * Web\SharedVariables\SharedVariablesController. The caller validates with rules() and authorizes `update`.
 */
class UpdateSharedVariable
{
    use AsAction;

    /**
     * The rules of Show::syncData(true) for a shared variable (messages: ValidationPatterns::environmentVariableKeyMessages('key')).
     *
     * @return array<string, mixed>
     */
    public static function rules(): array
    {
        return [
            'key' => ValidationPatterns::environmentVariableKeyRules(),
            'value' => 'nullable',
            'comment' => 'nullable|string|max:256',
            'is_multiline' => 'required|boolean',
            'is_literal' => 'required|boolean',
            'is_shown_once' => 'required|boolean',
            'newLockedValue' => 'nullable|string',
        ];
    }

    /**
     * The browser never holds a locked value: a locked variable keeps its stored value unless a new one is given,
     * and stays locked.
     *
     * @param  array{key: string, value: ?string, comment: ?string, is_multiline: bool, is_literal: bool, is_shown_once: bool, newLockedValue: ?string}  $data
     */
    public function handle(SharedEnvironmentVariable $variable, array $data): SharedEnvironmentVariable
    {
        $variable->key = $data['key'];
        if (! $variable->is_shown_once) {
            $variable->value = $data['value'];
            $variable->is_shown_once = $data['is_shown_once'];
        } elseif (filled($data['newLockedValue'])) {
            $variable->value = $data['newLockedValue'];
        }
        $variable->comment = $data['comment'];
        $variable->is_multiline = $data['is_multiline'];
        $variable->is_literal = $data['is_literal'];
        $variable->save();

        return $variable;
    }

    /**
     * Show::lock(): the value is never shown again.
     */
    public function lock(SharedEnvironmentVariable $variable): void
    {
        $variable->is_shown_once = true;
        $variable->save();
    }
}
