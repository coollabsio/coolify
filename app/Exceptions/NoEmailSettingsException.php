<?php

namespace App\Exceptions;

use Exception;

/**
 * Nobody set up SMTP or Resend for this instance, so it cannot send an email.
 */
class NoEmailSettingsException extends Exception
{
    public function __construct()
    {
        parent::__construct('No email settings found.');
    }
}
