<?php

namespace Database\Factories;

use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Factories\Factory;

class ServerFactory extends Factory
{
    public function definition(): array
    {
        return [
            'name' => preg_replace(ValidationPatterns::INVALID_NAME_CHARACTERS_PATTERN, '', fake()->unique()->name()),
            'ip' => fake()->unique()->ipv4(),
            'private_key_id' => 1,
        ];
    }
}
