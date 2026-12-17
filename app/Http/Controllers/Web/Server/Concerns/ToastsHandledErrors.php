<?php

namespace App\Http\Controllers\Web\Server\Concerns;

use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;

/**
 * The text of the error toast that handleError() shows for an exception of a Livewire action.
 */
trait ToastsHandledErrors
{
    /**
     * HTML-escaped, for a toast description.
     */
    protected function handledErrorMessage(\Throwable $e): string
    {
        try {
            $message = (string) handleError($e);
        } catch (HttpExceptionInterface $abort) {
            throw $abort;
        } catch (\Throwable $handled) {
            $message = $handled->getMessage();
        }

        return e($message);
    }
}
