<?php

namespace App\Http\Controllers;

use App\Support\Reicons;
use Illuminate\Http\Response;

class ReiconSpriteController extends Controller
{
    public function __invoke(): Response
    {
        // The URL carries a hash of the icons, so a changed icon set gets a new URL.
        return response(Reicons::sprite(), 200, [
            'Content-Type' => 'image/svg+xml',
            'Cache-Control' => 'public, max-age=31536000, immutable',
        ]);
    }
}
