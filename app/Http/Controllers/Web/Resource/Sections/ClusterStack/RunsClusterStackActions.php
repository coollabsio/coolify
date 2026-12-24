<?php

namespace App\Http\Controllers\Web\Resource\Sections\ClusterStack;

use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\NodeStack;
use App\Models\User;
use App\Support\ClusterStackSettings;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\ValidationException;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;
use Throwable;

/**
 * The endpoints of the Sections\ClusterStack*Section classes.
 *
 * @see ClusterStackSettings The actions, which authorize the user.
 */
trait RunsClusterStackActions
{
    use ToastsHandledErrors;

    /**
     * Runs an action on the stack of the route. It answers its success toast and the saved values of the form, a 422 with
     * the errors by form field, or an error toast with `failed`.
     *
     * @param  callable(NodeStack, User): ?string  $action  The text of the success toast, or null without a change.
     * @param  (callable(NodeStack): array<string, mixed>)|null  $values  The saved values of the form.
     * @param  bool  $errorsAsToast  For a setting that saves when the user selects it: Livewire shows its validation error as a toast.
     */
    private function runOnStack(Request $request, callable $action, ?callable $values = null, bool $errorsAsToast = false): JsonResponse
    {
        /** @var NodeStack $stack */
        $stack = ConfigurationResource::fromRequest($request)->resource;
        try {
            $message = $action($stack, $request->user());
        } catch (AuthorizationException|HttpExceptionInterface $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            if ($exception instanceof ValidationException && ! $errorsAsToast) {
                throw $exception;
            }

            return SectionResponse::toasts([['error', 'Error', $this->handledErrorMessage($exception)]], ['failed' => true]);
        }

        return SectionResponse::toasts($message === null ? [] : [['success', 'Success', $message]], [
            'values' => $values === null ? null : $values($stack->refresh()),
        ]);
    }

    /**
     * A text of the JSON body as the user typed it: TrimStrings and ConvertEmptyStringsToNull change $request->input(), but
     * skip Livewire requests.
     */
    private function text(Request $request, string $field): string
    {
        $body = json_decode($request->getContent(), true);
        $value = is_array($body) ? ($body[$field] ?? '') : '';
        if (! is_string($value)) {
            throw ValidationException::withMessages([$field => 'This field must be a text.']);
        }

        return $value;
    }
}
