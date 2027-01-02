<?php

use App\Models\PrivateKey;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

/** Sends a form as JSON, as the Svelte sections do. */
function dataPost(LaravelGoWebBrowser $browser, string $path, array $body = [], string $method = 'POST'): LaravelGoWebReply
{
    return $browser->send($method, $path, $body, [...DATA_JSON, 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? '')]);
}

function dataId(string $type): int
{
    return DB::table(DATA_MODELS[$type][0])->where('uuid', DATA_MODELS[$type][1])->value('id');
}

/** Every server of the team gets a key, so that the SSH commands run. */
function dataKey(): void
{
    if (DB::table('private_keys')->where('uuid', 'data-key')->exists()) {
        return;
    }
    static $key;
    $key ??= PrivateKey::generateNewKeyPair('ed25519')['private_key'];
    $team = DB::table('projects')->where('uuid', 'project-shop')->value('team_id');
    $id = DB::table('private_keys')->insertGetId(['uuid' => 'data-key', 'name' => 'Data', 'private_key' => Crypt::encryptString($key), 'team_id' => $team, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    DB::table('servers')->where('team_id', $team)->update(['private_key_id' => $id]);
}

/** Adds a variable to a resource and returns its ID. */
function dataVariable(string $type, string $key, ?string $value, array $more = []): int
{
    return DB::table('environment_variables')->insertGetId([
        'uuid' => strtolower("env-$type-$key-".((int) ($more['is_preview'] ?? 0))), 'key' => $key, 'value' => $value === null ? null : Crypt::encrypt($value),
        'resourceable_type' => DATA_MODELS[$type][2], 'resourceable_id' => dataId($type), 'version' => '4.7.13', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01',
        'is_preview' => false, 'is_literal' => false, 'is_multiline' => false, 'is_shown_once' => false, 'is_required' => false, 'uses_legacy_escaping' => false, ...$more,
    ]);
}

const DATA_COMPOSE = <<<'YAML'
services:
  web:
    image: nginx:1.27
    environment:
      - SERVICE_URL_WEB_80
      - "GREETING=${GREETING:-hello}"
      - "FIXED=plain" # Never changes
      - "DERIVED=${GREETING}-${TOKEN:?needed}"
      - PASSED
    ports: ['80']
  worker:
    image: busybox
    environment:
      TOKEN: ${TOKEN:?needed}
      LEVEL: 3
      FIXED: other
YAML;

/** Variables with every flag, and a Compose file for the application and the service. */
function dataVariables(string $type): array
{
    if ($type !== 'database') {
        DB::table(DATA_MODELS[$type][0])->where('id', dataId($type))->update(['docker_compose_raw' => DATA_COMPOSE, 'docker_compose' => DATA_COMPOSE]
            + ($type === 'application' ? ['build_pack' => 'dockercompose', 'git_repository' => 'coollabsio/coolify-examples', 'dockerfile' => null] : []));
    }
    $team = DB::table('projects')->where('uuid', 'project-shop')->first();
    // PHP reads the variables without an order. The rows of the fixtures are not in the order of their IDs.
    DB::table('environment_variables')->delete();
    $shared = fn (string $scope, string $key, string $value, array $more) => DB::table('shared_environment_variables')->insert(['key' => $key, 'value' => Crypt::encryptString($value), 'type' => $scope, 'team_id' => $team->team_id, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01', ...$more]);
    $shared('team', 'DOMAIN', 'bakery.example', []);
    $shared('project', 'REGION', 'eu', ['project_id' => $team->id]);
    $shared('project', 'HIDDEN', 'locked away', ['project_id' => $team->id, 'is_shown_once' => true]);

    return [
        'plain' => dataVariable($type, 'PLAIN', 'text with $sign', ['order' => 1, 'comment' => 'A <b>note</b>']),
        'shared' => dataVariable($type, 'ADDRESS', '{{team.DOMAIN}}', ['order' => 2, 'is_shared' => true, 'uses_legacy_escaping' => true]),
        'secret' => dataVariable($type, 'SECRET', 'do not show', ['order' => 3, 'is_shown_once' => true]),
        'lines' => dataVariable($type, 'LINES', "one\ntwo", ['order' => 4, 'is_multiline' => true, 'is_literal' => true]),
        'required' => dataVariable($type, 'GREETING', null, ['order' => 5, 'is_required' => true]),
        'reference' => dataVariable($type, 'COPY', '${PLAIN}', ['order' => 6]),
        'magic' => dataVariable($type, 'SERVICE_URL_WEB', 'http://web.example', ['order' => 7]),
        'token' => dataVariable($type, 'TOKEN', '{{project.REGION}}-{{project.HIDDEN}}', ['order' => 8, 'uses_legacy_escaping' => true]),
        ...($type === 'application' ? [
            'preview' => dataVariable($type, 'PLAIN', 'text with $sign', ['order' => 1, 'is_preview' => true]),
            'copied' => dataVariable($type, 'SECRET', 'old', ['order' => 2, 'is_preview' => true, 'is_production_value_copy' => true]),
        ] : []),
    ];
}

describe('environment variables', function () {
    it('show the value of one variable', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            $ids = dataVariables($type);
            $browser->login($user);
            foreach ($ids as $id) {
                dataPost($browser, DATA_PATHS[$type]."/environment-variables/$id/values");
                dataPost($browser, DATA_PATHS[$type]."/environment-variables/$id/copy");
            }
            dataPost($browser, DATA_PATHS[$type].'/environment-variables/999999/values');
            dataPost($browser, DATA_PATHS[$type === 'database' ? 'service' : 'database'].'/environment-variables/'.$ids['plain'].'/copy');
        });
    })->with(['owner', 'member', 'granted', 'undecided'])->with(['application', 'service', 'database']);

    it('refuse a request without a login or a token', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $id = dataVariables('application')['plain'];
            dataPost($browser, DATA_PATHS['application']."/environment-variables/$id/values");
            $browser->login('owner');
            $browser->cookies['XSRF-TOKEN-HTTP'] = 'x';
            dataPost($browser, DATA_PATHS['application']."/environment-variables/$id/delete");
        });
    });

    it('add a variable', function (string $user, string $type, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $form) {
            $browser->random(['uuid']);
            dataVariables($type);
            $browser->login($user);
            $flags = ['is_multiline' => false, 'is_literal' => false, 'is_runtime' => true, 'is_buildtime' => true];
            dataPost($browser, DATA_PATHS[$type].'/environment-variables/add', $form + $flags);
        });
    })->with([['owner', 'application'], ['owner', 'service'], ['owner', 'database'], ['member', 'application'], ['granted', 'database'], ['granted', 'application']])->with([
        'plain' => [['key' => ' NEW.KEY ', 'value' => 'a "quoted" value', 'comment' => 'why']],
        'empty preview' => [['key' => 'NEW', 'value' => 'x', 'copy_value_to_preview' => false]],
        'flags' => [['key' => 'NEW', 'value' => '1', 'is_literal' => true, 'is_runtime' => false]],
        'shared' => [['key' => 'NEW', 'value' => '{{team.DOMAIN}}']],
        'shared project' => [['key' => 'NEW', 'value' => '{{project.REGION}}{{environment.X}}']],
        'taken' => [['key' => 'PLAIN', 'value' => '1']],
        'bad key' => [['key' => '1-A', 'value' => '1']],
        'long key' => [['key' => str_repeat('A', 256), 'value' => ['a'], 'is_literal' => 'maybe', 'is_multiline' => null, 'comment' => str_repeat('c', 257)]],
        'nothing' => [[]],
    ]);

    it('update a variable', function (string $user, string $type, string $name, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $name, $form) {
            $id = dataVariables($type)[$name];
            $browser->login($user);
            $flags = ['is_multiline' => false, 'is_literal' => false, 'is_runtime' => true, 'is_buildtime' => true];
            dataPost($browser, DATA_PATHS[$type]."/environment-variables/$id/update", $form + $flags);
        });
    })->with([['owner', 'application'], ['owner', 'service'], ['owner', 'database'], ['member', 'application'], ['granted', 'database']])->with([
        'value' => ['plain', ['key' => 'PLAIN', 'value' => 'new', 'comment' => null]],
        'same' => ['plain', ['key' => 'PLAIN', 'value' => 'text with $sign', 'comment' => 'A <b>note</b>']],
        'renamed' => ['plain', ['key' => 'RENAMED', 'value' => 'new', 'is_buildtime' => false]],
        'taken' => ['plain', ['key' => 'ADDRESS', 'value' => 'new']],
        'bad key' => ['plain', ['key' => 'A B', 'value' => 'new', 'comment' => str_repeat('c', 257)]],
        'locked' => ['secret', ['key' => 'SECRET', 'value' => 'ignored', 'newLockedValue' => 'next']],
        'locked without a value' => ['secret', ['key' => 'SECRET', 'value' => 'ignored']],
        'required' => ['required', ['key' => 'GREETING', 'value' => '']],
        'required with a value' => ['required', ['key' => 'GREETING', 'value' => 'hi']],
        'Compose name' => ['required', ['key' => 'OTHER', 'value' => 'hi']],
        'containers' => ['plain', ['key' => 'PLAIN', 'value' => 'new', 'allContainers' => false, 'compose_services' => ['web']]],
        'all containers' => ['plain', ['key' => 'PLAIN', 'value' => 'new', 'allContainers' => true, 'compose_services' => ['web']]],
        'no container' => ['plain', ['key' => 'PLAIN', 'value' => 'new', 'allContainers' => false, 'compose_services' => []]],
        'unknown container' => ['plain', ['key' => 'PLAIN', 'value' => 'new', 'allContainers' => false, 'compose_services' => ['nope']]],
        'invalid' => ['plain', ['value' => ['x'], 'is_literal' => 'x']],
    ]);

    it('lock, delete and reset a variable', function (string $user, string $type, string $action) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $action) {
            $ids = dataVariables($type);
            $browser->login($user);
            foreach ($ids as $id) {
                dataPost($browser, DATA_PATHS[$type]."/environment-variables/$id/$action");
            }
        });
    })->with([['owner', 'application'], ['owner', 'service'], ['owner', 'database'], ['member', 'application'], ['granted', 'database'], ['undecided', 'service']])->with(['lock', 'delete', 'compose-default']);

    it('change the availability of many variables', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            $ids = array_values(dataVariables($type));
            $foreign = dataVariable($type === 'database' ? 'service' : 'database', 'FOREIGN', 'x');
            $browser->login($user);
            $path = DATA_PATHS[$type].'/environment-variables/availability';
            dataPost($browser, $path, ['field' => 'is_buildtime', 'value' => false, 'ids' => [...$ids, $foreign]]);
            dataPost($browser, $path, ['field' => 'is_buildtime', 'value' => false, 'ids' => $ids]);
            dataPost($browser, $path, ['field' => 'is_runtime', 'value' => 0, 'ids' => [(string) $ids[0]]]);
            dataPost($browser, $path, ['field' => 'is_runtime', 'value' => 0, 'ids' => ['-1']]);
            dataPost($browser, $path, ['field' => 'key', 'value' => 'x', 'ids' => ['a']]);
            dataPost($browser, $path, []);
        });
    })->with([['owner', 'application'], ['owner', 'service'], ['owner', 'database'], ['member', 'application'], ['granted', 'database']]);

    it('save the settings', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            $browser->login($user);
            foreach (['include_coolify_default_variables', 'redact_all_env_values_in_logs', ...($type === 'application' ? ['is_env_sorting_enabled', 'use_build_secrets'] : []), 'other'] as $setting) {
                foreach ([true, false, false, 'x'] as $value) {
                    dataPost($browser, DATA_PATHS[$type].'/environment-variables/settings', ['setting' => $setting, 'value' => $value]);
                }
            }
        });
    })->with([['owner', 'application'], ['owner', 'service'], ['owner', 'database'], ['member', 'application'], ['granted', 'database']]);

    it('save the developer view', function (string $type, string $text, ?string $preview = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $text, $preview) {
            $browser->random(['uuid']);
            dataVariables($type);
            $browser->login('owner');
            dataPost($browser, DATA_PATHS[$type].'/environment-variables/bulk', ['variables' => $text, 'variablesPreview' => $preview]);
        });
    })->with(['application', 'service', 'database'])->with([
        'empty' => [''],
        'changes' => ["# A comment\nGREETING='two words' # shown\nTOKEN=x\nPLAIN=text with \$sign\nNEW=\"a # b\"\n\nSECRET=(Locked)\nLINES=x\nCOPY=\nADDRESS=1 #\n", "PLAIN=other\nONLY=preview"],
        'flags' => ["GREETING=1\nTOKEN=1\n# coolify: literal buildtime=false\nPLAIN=text with \$sign\n# coolify: runtime=false\nNEW=1"],
        'containers' => ["GREETING=1\nTOKEN=1\n# coolify: containers=web,worker\nPLAIN=1"],
        'unknown container' => ["# coolify: containers=web,nope\nPLAIN=1"],
        'no container' => ["# coolify: containers\nPLAIN=1"],
        'unknown flag' => ["A=1\n# coolify: secret\nPLAIN=1"],
        'bad flag value' => ["# coolify: literal=1\nPLAIN=1"],
        'no flags' => ["# coolify:  \nPLAIN=1"],
        'flags without a variable' => ["# coolify: literal\n\nPLAIN=1"],
        'flags at the end' => ["PLAIN=1\n# coolify: literal"],
        'bad key' => ["GREETING=1\nBAD KEY=1"],
        'same key' => ["GREETING=1\n GREETING=2"],
        'bad preview' => ["GREETING=1\nTOKEN=1", "# coolify: secret\nA=1"],
        'magic' => ["GREETING=1\nTOKEN=1\nSERVICE_URL_WEB=https://new.example\nSERVICE_NAME_X=1"],
    ]);

    it('keep null and an empty text apart', function (string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type) {
            dataVariables($type);
            $ids = [dataVariable($type, 'UNSET', null, ['order' => 9]), dataVariable($type, 'EMPTY', '', ['order' => 10])];
            $default = dataVariable($type, 'GREETING', '', ['uuid' => 'env-default', 'order' => 11]);
            $browser->login('owner');
            $path = DATA_PATHS[$type].'/environment-variables';
            foreach ($ids as $i => $id) {
                dataPost($browser, "$path/$id/update", ['key' => ['UNSET', 'EMPTY'][$i], 'value' => '', 'comment' => 'new', 'is_multiline' => false, 'is_literal' => false, 'is_runtime' => true, 'is_buildtime' => true]);
            }
            dataPost($browser, "$path/bulk", ['variables' => "GREETING=\nTOKEN=x\nUNSET=\nEMPTY=\nPLAIN=", 'variablesPreview' => null]);
            dataPost($browser, "$path/$default/compose-default");
        });
    })->with(['application', 'service', 'database']);

    it('refuse the developer view of a user who cannot write', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $browser->login($user);
            dataPost($browser, DATA_PATHS['application'].'/environment-variables/bulk', ['variables' => 'A=1']);
        });
    })->with(['member', 'granted', 'undecided']);

    it('copy a value of the Compose file', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            dataVariables($type);
            $browser->login($user);
            foreach ([['FIXED', 'web'], ['FIXED', 'worker'], ['LEVEL', 'worker'], ['DERIVED', 'web', true], ['GREETING', 'web'], ['FIXED', null], ['NONE', 'web'], [null, ['a']]] as $case) {
                [$key, $service, $preview] = $case + [2 => null];
                dataPost($browser, DATA_PATHS[$type].'/environment-variables/hardcoded-copy', ['key' => $key, 'service' => $service, 'preview' => $preview]);
            }
        });
    })->with(['owner', 'member'])->with(['application', 'service', 'database']);
});
