<?php

namespace App\Actions\Source;

use App\Exceptions\GithubAppException;
use Throwable;

/**
 * The toast of a GitHub App source action: [type, message]. The type is the Livewire event name.
 */
final class GithubAppToast
{
    public const UNSUPPORTED_KEY = 'The selected private key format is not supported for GitHub Apps. <br><br>Please use an RSA private key in PEM format (BEGIN RSA PRIVATE KEY). <br><br>OpenSSH format keys (BEGIN OPENSSH PRIVATE KEY) are not supported.';

    /**
     * The message for an error of an unsupported private key format, or null for another error.
     */
    public static function unsupportedKey(Throwable $e): ?string
    {
        $message = $e->getMessage();

        return str_contains($message, 'DECODER routines::unsupported') || str_contains($message, 'parse your key') || $message === GithubAppException::INVALID_KEY
            ? self::UNSUPPORTED_KEY
            : null;
    }
}
