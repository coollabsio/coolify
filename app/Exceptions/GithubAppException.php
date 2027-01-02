<?php

namespace App\Exceptions;

use Illuminate\Http\Client\ConnectionException;
use RuntimeException;
use Throwable;

/**
 * Coolify cannot use a GitHub App. The code is the HTTP status of the API answer: 422 for the settings of the app, and 502
 * when GitHub gives no token or does not answer.
 */
class GithubAppException extends RuntimeException
{
    public const INVALID_KEY = 'The private key of this GitHub App is not valid.';

    public const NO_CONNECTION = 'Could not connect to the GitHub API. Check the API URL of the GitHub App and the network connection of Coolify.';

    /**
     * The failure to show to an API client, or null for an error that is not about the GitHub App or its connection.
     */
    public static function from(Throwable $e): ?self
    {
        return match (true) {
            $e instanceof self => $e,
            $e instanceof GithubClockException => new self(str_replace('<br>', ' ', $e->getMessage()), 502, $e),
            $e instanceof ConnectionException, $e instanceof RefusedUrlException => new self(self::NO_CONNECTION, 502, $e),
            default => null,
        };
    }
}
