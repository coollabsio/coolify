<?php

namespace App\Http\Controllers\Web\Server\Concerns;

use Illuminate\Http\JsonResponse;
use Illuminate\Validation\ValidationException;

/**
 * JSON answers of the server proxy, log drain, and Cloudflare Tunnel endpoints: the toasts that the Livewire
 * method dispatches, in the ServerToast format of components/server/api.ts ([type, title or null, HTML]).
 */
trait AnswersWithToasts
{
    /**
     * @param  list<array{0: string, 1: string|null, 2: string}>  $toasts
     * @param  array<string, mixed>  $data
     */
    protected function toasts(array $toasts, array $data = []): JsonResponse
    {
        return response()->json([...$data, 'toasts' => $toasts]);
    }

    /**
     * handleError(): the message of the exception as an error toast. A validation error also lists its fields.
     *
     * @param  array<string, mixed>  $data
     */
    protected function errorToast(\Throwable $e, array $data = []): JsonResponse
    {
        if ($e instanceof ValidationException) {
            $data['errors'] = collect($e->errors())->map(fn (array $messages): string => $messages[0])->all();
        }

        return $this->toasts([['error', null, e($e->getMessage())]], $data);
    }
}
