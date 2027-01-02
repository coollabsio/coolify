<?php

namespace App\Actions\Shared;

use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\ResourceLimits::submit() and its Svelte endpoint (Sections\ResourceLimitsSection): the CPU
 * and memory limits of an application or standalone database. The caller authorizes `update`, fills the defaults of
 * empty fields with withDefaults(), and validates with RULES, MESSAGES, and ATTRIBUTES.
 */
class SaveResourceLimits
{
    use AsAction;

    public const RULES = [
        'limitsMemory' => ['required', 'string', 'regex:/^(0|\d+[bBkKmMgG])$/'],
        'limitsMemorySwap' => ['required', 'string', 'regex:/^(0|\d+[bBkKmMgG])$/'],
        'limitsMemorySwappiness' => 'required|integer|min:0|max:100',
        'limitsMemoryReservation' => ['required', 'string', 'regex:/^(0|\d+[bBkKmMgG])$/'],
        'limitsCpus' => ['nullable', 'string', 'regex:/^\d*\.?\d+$/'],
        'limitsCpuset' => ['nullable', 'string', 'regex:/^\d+([,-]\d+)*$/'],
        'limitsCpuShares' => 'nullable|integer|min:0',
    ];

    public const ATTRIBUTES = [
        'limitsMemory' => 'memory',
        'limitsMemorySwap' => 'swap',
        'limitsMemorySwappiness' => 'swappiness',
        'limitsMemoryReservation' => 'reservation',
        'limitsCpus' => 'cpus',
        'limitsCpuset' => 'cpuset',
        'limitsCpuShares' => 'cpu shares',
    ];

    public const MESSAGES = [
        'limitsMemory.regex' => 'Maximum Memory Limit must be a number followed by a unit (b, k, m, g). Example: 256m, 1g. Use 0 for unlimited.',
        'limitsMemorySwap.regex' => 'Maximum Swap Limit must be a number followed by a unit (b, k, m, g). Example: 256m, 1g. Use 0 for unlimited.',
        'limitsMemoryReservation.regex' => 'Soft Memory Limit must be a number followed by a unit (b, k, m, g). Example: 256m, 1g. Use 0 for unlimited.',
        'limitsCpus.regex' => 'Number of CPUs must be a number (integer or decimal). Example: 0.5, 2.',
        'limitsCpuset.regex' => 'CPU sets must be a comma-separated list of CPU numbers or ranges. Example: 0-2 or 0,1,3.',
        'limitsMemorySwappiness.integer' => 'Swappiness must be a whole number between 0 and 100.',
        'limitsMemorySwappiness.min' => 'Swappiness must be between 0 and 100.',
        'limitsMemorySwappiness.max' => 'Swappiness must be between 0 and 100.',
        'limitsCpuShares.integer' => 'CPU Weight must be a whole number.',
        'limitsCpuShares.min' => 'CPU Weight must be a positive number.',
    ];

    /**
     * The same rules as RULES for the snake_case fields of an API request, which may send only some fields.
     * Memory also accepts the other Docker formats that older API clients send: a byte count, a decimal value, and
     * `-1` for unlimited swap.
     *
     * @return array<string, mixed>
     */
    public static function apiRules(): array
    {
        $memory = 'regex:/^\d+(\.\d+)?([kKmMgG]?[bB]?)$/';

        return [
            'limits_memory' => ['sometimes', 'string', $memory],
            'limits_memory_swap' => ['sometimes', 'string', 'regex:/^(-1|\d+(\.\d+)?([kKmMgG]?[bB]?))$/'],
            'limits_memory_swappiness' => ['sometimes', 'integer', 'min:0', 'max:100'],
            'limits_memory_reservation' => ['sometimes', 'string', $memory],
            'limits_cpus' => ['sometimes', 'string', 'regex:/^\d*\.?\d+$/'],
            'limits_cpuset' => ['sometimes', 'nullable', 'string', 'regex:/^\d+([,-]\d+)*$/'],
            'limits_cpu_shares' => ['sometimes', 'integer', 'min:0'],
        ];
    }

    /**
     * The form fields of the resource (the Livewire properties after mount()).
     *
     * @return array{limitsCpus: mixed, limitsCpuset: mixed, limitsCpuShares: mixed, limitsMemory: mixed, limitsMemorySwap: mixed, limitsMemorySwappiness: mixed, limitsMemoryReservation: mixed}
     */
    public static function fields(Model $resource): array
    {
        return [
            'limitsCpus' => $resource->limits_cpus,
            'limitsCpuset' => $resource->limits_cpuset,
            'limitsCpuShares' => $resource->limits_cpu_shares,
            'limitsMemory' => $resource->limits_memory,
            'limitsMemorySwap' => $resource->limits_memory_swap,
            'limitsMemorySwappiness' => $resource->limits_memory_swappiness,
            'limitsMemoryReservation' => $resource->limits_memory_reservation,
        ];
    }

    /**
     * The defaults that submit() sets for empty fields before it validates.
     *
     * @param  array<string, mixed>  $fields
     * @return array<string, mixed>
     */
    public static function withDefaults(array $fields): array
    {
        if (! ($fields['limitsMemory'] ?? null)) {
            $fields['limitsMemory'] = '0';
        }
        if (! ($fields['limitsMemorySwap'] ?? null)) {
            $fields['limitsMemorySwap'] = '0';
        }
        if (($fields['limitsMemorySwappiness'] ?? null) === '' || is_null($fields['limitsMemorySwappiness'] ?? null)) {
            $fields['limitsMemorySwappiness'] = 60;
        }
        if (! ($fields['limitsMemoryReservation'] ?? null)) {
            $fields['limitsMemoryReservation'] = '0';
        }
        if (! ($fields['limitsCpus'] ?? null)) {
            $fields['limitsCpus'] = '0';
        }
        if (($fields['limitsCpuset'] ?? null) === '') {
            $fields['limitsCpuset'] = null;
        }
        if (($fields['limitsCpuShares'] ?? null) === '' || is_null($fields['limitsCpuShares'] ?? null)) {
            $fields['limitsCpuShares'] = 1024;
        }

        return $fields;
    }

    /**
     * @param  array<string, mixed>  $fields  Validated fields.
     */
    public function handle(Model $resource, array $fields): void
    {
        $resource->limits_cpus = $fields['limitsCpus'];
        $resource->limits_cpuset = $fields['limitsCpuset'];
        $resource->limits_cpu_shares = (int) $fields['limitsCpuShares'];
        $resource->limits_memory = $fields['limitsMemory'];
        $resource->limits_memory_swap = $fields['limitsMemorySwap'];
        $resource->limits_memory_swappiness = (int) $fields['limitsMemorySwappiness'];
        $resource->limits_memory_reservation = $fields['limitsMemoryReservation'];
        $resource->save();
    }
}
