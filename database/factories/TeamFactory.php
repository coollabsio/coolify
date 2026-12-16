<?php

namespace Database\Factories;

use App\Models\Team;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Factories\Factory;

/**
 * @extends Factory<Team>
 */
class TeamFactory extends Factory
{
    protected $model = Team::class;

    /**
     * Define the model's default state.
     *
     * @return array<string, mixed>
     */
    public function definition(): array
    {
        return [
            'name' => preg_replace(ValidationPatterns::INVALID_NAME_CHARACTERS_PATTERN, '', $this->faker->company()).' Team',
            'description' => $this->faker->sentence(),
            'personal_team' => false,
            'show_boarding' => false,
            'is_mcp_server_enabled' => true,
        ];
    }

    /**
     * Indicate that the team is a personal team.
     */
    public function personal(): static
    {
        return $this->state(fn (array $attributes) => [
            'personal_team' => true,
            'name' => Team::personalTeamName($this->faker->firstName()),
        ]);
    }
}
