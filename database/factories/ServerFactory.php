<?php

namespace Database\Factories;

use Illuminate\Database\Eloquent\Factories\Factory;

class ServerFactory extends Factory
{
    public function definition(): array
    {
        return [
            // Server names may not contain an apostrophe (ValidationPatterns::NAME_PATTERN).
            'name' => str_replace("'", '', fake()->unique()->name()),
            'ip' => fake()->unique()->ipv4(),
            'private_key_id' => 1,
        ];
    }
}
