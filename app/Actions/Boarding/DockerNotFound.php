<?php

namespace App\Actions\Boarding;

/**
 * Docker is missing or older than the minimum version (ValidateBoardingServer::docker()). The onboarding stays on
 * the "Server Validation" step.
 */
class DockerNotFound extends \Exception {}
