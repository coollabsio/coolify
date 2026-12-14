<?php

use App\Mcp\Servers\CoolifyServer;
use Laravel\Mcp\Facades\Mcp;

Mcp::web('/mcp', CoolifyServer::class)
    ->middleware(['mcp.enabled', 'api.ip.allowed', 'auth:sanctum', 'throttle:api', 'api.token.team', 'mcp.team.enabled']);
