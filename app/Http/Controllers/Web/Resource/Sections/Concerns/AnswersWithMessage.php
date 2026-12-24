<?php

namespace App\Http\Controllers\Web\Resource\Sections\Concerns;

use App\Http\Controllers\Web\Resource\SectionResponse;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\ValidationException;
use Throwable;

/**
 * The answer of a section action that returns its success message: a success toast and `done: true`, or an error toast
 * with the message of the exception (Livewire handleError()) and `done: false`.
 */
trait AnswersWithMessage
{
    /**
     * @param  callable(): ?string  $action  Null: nothing changed and no toast.
     */
    private function answer(callable $action): JsonResponse
    {
        try {
            $message = $action();
        } catch (ValidationException|ModelNotFoundException|AuthorizationException $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            return SectionResponse::toasts([['error', 'Error', e($exception->getMessage())]], ['done' => false]);
        }

        return SectionResponse::toasts($message === null ? [] : [['success', 'Success', e($message)]], ['done' => $message !== null]);
    }

    /**
     * A text of the JSON body as the user typed it: TrimStrings and ConvertEmptyStringsToNull change $request->input(), but
     * not a Livewire property.
     */
    private function typedText(Request $request, string $field): string
    {
        $value = json_decode($request->getContent(), true)[$field] ?? '';

        return is_string($value) ? $value : '';
    }
}
