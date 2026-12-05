<?php

namespace App\Livewire\Team;

use App\Models\Team;
use App\Support\ValidationPatterns;
use Livewire\Component;

class Create extends Component
{
    public string $name = '';

    public ?string $description = null;

    protected function rules(): array
    {
        return [
            'name' => ValidationPatterns::nameRules(pattern: ValidationPatterns::TEAM_NAME_PATTERN),
            'description' => ValidationPatterns::descriptionRules(),
        ];
    }

    protected function messages(): array
    {
        return array_merge(ValidationPatterns::combinedMessages(), ValidationPatterns::teamNameMessages());
    }

    public function submit()
    {
        try {
            $this->validate();
            $team = Team::create([
                'name' => $this->name,
                'description' => $this->description,
                'personal_team' => false,
                'is_mcp_server_enabled' => true,
            ]);
            auth()->user()->teams()->attach($team, ['role' => 'owner']);
            refreshSession($team);

            return redirectRoute($this, 'team.index');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}
