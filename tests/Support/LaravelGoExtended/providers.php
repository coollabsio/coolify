<?php

use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;

return static function (object $f, Closure $get): void {
    foreach (['github-apps' => GithubApp::class, 'gitlab-apps' => GitlabApp::class, 'gitea-apps' => GiteaApp::class] as $path => $model) {
        $base = '/api/v1/'.$path;
        $get($base, 401, 'anonymous');
        $get($base, 403, 'deploy');
        $get($base, 403, 'project');
        $private = ['client_secret' => Str::random(), 'webhook_secret' => Str::random()];
        if ($model !== GithubApp::class) {
            $private += ['access_token' => Str::random(), 'refresh_token' => Str::random()];
        }
        if ($model === GitlabApp::class) {
            unset($private['webhook_secret']);
            $private['webhook_token'] = Str::random();
            $private += ['clone_access_token' => Str::random(), 'clone_refresh_token' => Str::random()];
        }
        $data = [
            'api_url' => 'https://git.example.test/api',
            'html_url' => 'https://git.example.test',
        ] + $private;
        if ($model === GithubApp::class) {
            $data['webhook_events'] = ['push', 'pull_request'];
        }
        $own = $model::create($data + ['name' => 'Owned', 'team_id' => $f->team->id]);
        $hidden = $model::create($data + ['name' => 'Other', 'team_id' => $f->other->team->id]);
        $shared = $model::create($data + ['name' => 'Shared', 'team_id' => $f->other->team->id, 'is_system_wide' => true]);
        if ($model === GiteaApp::class) {
            $shared->update(['refresh_token' => '']);
        }
        $read = collect($get($base, 200)->json())->keyBy('uuid');
        $sensitive = collect($get($base, 200, 'sensitive')->json())->keyBy('uuid');
        expect($read->has($hidden->uuid))->toBeFalse()
            ->and($sensitive->has($hidden->uuid))->toBeFalse();
        foreach ($private as $field => $value) {
            expect(array_key_exists($field, $read[$own->uuid]))->toBeFalse()
                ->and(array_key_exists($field, $sensitive[$shared->uuid]))->toBeFalse()
                ->and($sensitive[$own->uuid][$field] === $value)->toBeTrue();
        }
        if ($model === GiteaApp::class) {
            expect($read[$own->uuid]['is_connected'])->toBeTrue()
                ->and($sensitive[$shared->uuid]['is_connected'])->toBeFalse();
        } elseif ($model === GitlabApp::class) {
            expect(array_key_exists('app_secret', $sensitive[$own->uuid]))->toBeFalse();
            $legacy = Str::random();
            DB::table('gitlab_apps')->where('id', $own->id)->update(['webhook_token' => $legacy]);
            $sources = collect($get($base, 200, 'root')->json())->keyBy('uuid');
            expect($sources[$own->uuid]['webhook_token'] === $legacy)->toBeTrue();
        }
    }

    $token = CloudProviderToken::create([
        'name' => 'Provider', 'provider' => 'hetzner', 'team_id' => $f->team->id, 'token' => Str::random(),
    ]);
    DB::table('servers')->where('id', $f->server->id)->update(['cloud_provider_token_id' => $token->id]);
    $script = CloudInitScript::create([
        'name' => 'Cloud-init', 'team_id' => $f->team->id, 'script' => "#cloud-config\npackages: []",
    ]);
    foreach (['cloud-tokens' => [$token, 'token'], 'cloud-init-scripts' => [$script, 'script']] as $path => [$row, $field]) {
        $base = '/api/v1/'.$path;
        $detail = $base.'/'.$row->uuid;
        $get($base, 401, 'anonymous');
        $get($detail, 403, 'deploy');
        $get($detail, 403, 'server');
        $get($base, 403, 'member');
        $get($detail, 403, 'member');
        $get($detail, 404, 'foreign');
        $get($base.'/missing', 404);
        $get($base, 200, 'foreign')->assertJsonCount(0);
        $get($base, 200)->assertJsonCount(1)->assertJsonMissingPath('0.'.$field);
        $get($detail, 200)->assertJsonMissingPath($field)->assertJsonMissingPath('id');
        expect($get($base, 200, 'root')->json('0.'.$field) === $row->$field)->toBeTrue();
        $result = $get($detail, 200, 'sensitive');
        expect($result->json($field) === $row->$field)->toBeTrue();
        if ($field === 'token') {
            $result->assertJsonPath('servers_count', 1);
        } else {
            $result->assertJsonMissingPath('team_id');
        }
    }
};
