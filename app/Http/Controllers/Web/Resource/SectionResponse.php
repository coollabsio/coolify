<?php

namespace App\Http\Controllers\Web\Resource;

use Illuminate\Http\JsonResponse;

/**
 * The JSON answer of a section endpoint, for components/resource/section.ts sectionRequest():
 * {toasts: [{type, title, description}]}. Descriptions are HTML: escape dynamic text with e().
 */
final class SectionResponse
{
    /**
     * @param  list<array{0: 'success'|'error'|'info'|'warning', 1: string, 2?: string}>  $toasts  [type, title, description]
     * @param  array<string, mixed>  $data  Extra fields for the client.
     */
    public static function toasts(array $toasts, array $data = [], int $status = 200): JsonResponse
    {
        return response()->json([
            ...$data,
            'toasts' => array_map(fn (array $toast): array => [
                'type' => $toast[0],
                'title' => $toast[1],
                'description' => $toast[2] ?? '',
            ], $toasts),
        ], $status);
    }

    /**
     * Livewire dispatch('success', $message): the title "Success" and the message as the description.
     */
    public static function success(string $description): JsonResponse
    {
        return self::toasts([['success', 'Success', $description]]);
    }

    /**
     * Livewire dispatch('error', $message) / handleError(): the title "Error" and the message as the description.
     */
    public static function error(string $description): JsonResponse
    {
        return self::toasts([['error', 'Error', $description]]);
    }
}
