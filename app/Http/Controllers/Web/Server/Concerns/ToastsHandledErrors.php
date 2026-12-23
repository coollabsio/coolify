<?php

namespace App\Http\Controllers\Web\Server\Concerns;

use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;

/**
 * The text of the error toast that handleError() shows for an exception of a Livewire action (a duplicate name or a
 * rate limit, not the raw exception text).
 */
trait ToastsHandledErrors
{
    /**
     * HTML-escaped, for a toast description.
     */
    protected function handledErrorMessage(\Throwable $e): string
    {
        return e($this->handledErrorText($e));
    }

    /**
     * Not escaped, for a caller that escapes the toast description itself.
     */
    protected function handledErrorText(\Throwable $e): string
    {
        try {
            return (string) handleError($e);
        } catch (HttpExceptionInterface $abort) {
            throw $abort;
        } catch (\Throwable $handled) {
            return $handled->getMessage();
        }
    }
}
