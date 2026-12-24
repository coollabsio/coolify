<?php

use App\Models\Application;
use App\Models\Service;
use App\Models\StandalonePostgresql;
use App\Models\Tag;
use Illuminate\Support\Facades\DB;

const RESOURCE_APP = '/project/project-shop/environment/env-production/application/app-shop';
const RESOURCE_SERVICE = '/project/project-shop/environment/env-production/service/service-shop';
const RESOURCE_DATABASE = '/project/project-shop/environment/env-staging/database/postgres-shop';
const RESOURCE_JSON = ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest'];

function resourcePost(LaravelGoWebBrowser $browser, string $path, array $body = [], string $method = 'POST'): object
{
    $reply = $browser->send($method, $path, $body, [...RESOURCE_JSON, 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? '')]);

    return (object) ['status' => $reply->status, 'body' => json_decode($reply->body)];
}

function resourceTags(): void
{
    $team = DB::table('projects')->where('uuid', 'project-shop')->value('team_id');
    foreach (['shop', 'blue', 'a <b>'] as $name) {
        Tag::create(['name' => $name, 'team_id' => $team]);
    }
    foreach ([Application::firstWhere('uuid', 'app-shop'), Service::firstWhere('uuid', 'service-shop'), StandalonePostgresql::firstWhere('uuid', 'postgres-shop')] as $resource) {
        $resource->tags()->attach(Tag::firstWhere('name', 'shop'));
    }
}

describe('resource page frame', function () {
    it('has the same props for each access', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path) {
            resourceTags();
            $browser->login($user);
            $browser->get("$path?ui=svelte");
            $browser->visit($path);
        });
    })->with(['owner', 'member', 'granted', 'root', 'undecided', 'guarded'])->with([RESOURCE_APP.'/tags', RESOURCE_SERVICE.'/tags', RESOURCE_DATABASE.'/tags']);
});
