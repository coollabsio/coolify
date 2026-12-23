<?php

namespace App\Actions\Server;

/**
 * UpdateServerGeneralSettings refused a value. `reset` holds the saved values of the refused fields, which the
 * form shows again.
 */
class ServerSettingsRejected extends \Exception
{
    /**
     * @param  array<string, mixed>  $reset
     */
    public function __construct(string $message, public readonly array $reset = [])
    {
        parent::__construct($message);
    }
}
