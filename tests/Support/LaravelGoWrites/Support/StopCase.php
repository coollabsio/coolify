<?php

namespace Tests\Support\LaravelGoWrites\Support;

/**
 * Ends a run after a failure that makes the next calls useless. The failure is in Calls::$failures.
 */
final class StopCase extends \RuntimeException {}
