<?php

use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Component;
use Livewire\Livewire;

uses(RefreshDatabase::class);

it('shows no query to the user when a page action fails in the database', function () {
    $component = new class extends Component
    {
        public function save(): void
        {
            try {
                Team::query()->from('missing_table')->where('name', 'private-value')->get();
            } catch (Throwable $e) {
                handleError($e, $this);
            }
        }

        public function render(): string
        {
            return '<div></div>';
        }
    };

    Livewire::test($component::class)
        ->call('save')
        ->assertDispatched('error', fn (string $name, array $params) => str_contains(json_encode($params), 'A database error occurred')
            && ! str_contains(json_encode($params), 'missing_table')
            && ! str_contains(json_encode($params), 'private-value'));
});
