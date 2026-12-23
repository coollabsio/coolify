<?php

namespace App\Actions\Server\NewServer;

/**
 * Hostinger sold the VPS, but Coolify could not save it. The previous exception is the cause.
 */
class HostingerPurchaseNotSaved extends \Exception
{
    public function __construct(public readonly int $virtualMachineId, \Throwable $previous)
    {
        parent::__construct("Hostinger VPS {$virtualMachineId} was purchased but could not be saved in Coolify. Manage it in hPanel.", 0, $previous);
    }
}
