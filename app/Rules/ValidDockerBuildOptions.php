<?php

namespace App\Rules;

use App\Support\DockerBuildOptions;
use Closure;
use Illuminate\Contracts\Validation\ValidationRule;
use InvalidArgumentException;

class ValidDockerBuildOptions implements ValidationRule
{
    public function validate(string $attribute, mixed $value, Closure $fail): void
    {
        if ($value === null) {
            return;
        }
        if (! is_string($value)) {
            $fail('The :attribute must be a string.');

            return;
        }

        try {
            DockerBuildOptions::parse($value);
        } catch (InvalidArgumentException $exception) {
            $fail($exception->getMessage());
        }
    }
}
