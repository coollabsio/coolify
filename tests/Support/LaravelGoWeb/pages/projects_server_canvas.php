<?php

describe('server canvas', function () {
    it('has the same props', function (string $user, string $server) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server) {
            richWebServer();
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->visit('/server/'.webServerUuid($server).'/canvas');
            $browser->visit('/server/'.webServerUuid($server).'/resources');
            roundSentinelExpiry($browser);
        });
    })->with([['owner', 'Node 10'], ['owner', 'Foreign'], ['member', 'node 2'], ['granted', 'Node 10'], ['guarded', 'Node 10']]);
});
