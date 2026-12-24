<?php

use Illuminate\Support\Facades\Http;

/**
 * Docker Hub and GHCR answer 503, so ReadImageArchitectures cannot read an image and the image fits every server.
 * Call it before the other Http::fake() calls of the test.
 */
function fakeUnreadableImageRegistry(): void
{
    Http::fake([
        'registry-1.docker.io/*' => Http::response(null, 503),
        'auth.docker.io/*' => Http::response(null, 503),
        'ghcr.io/*' => Http::response(null, 503),
    ]);
}
