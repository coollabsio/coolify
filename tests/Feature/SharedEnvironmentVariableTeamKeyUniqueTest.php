<?php

use App\Models\InstanceSettings;
use App\Models\SharedEnvironmentVariable;
use App\Models\Team;
use App\Models\User;
use Illuminate\Database\Events\QueryExecuted;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Schema;

uses(RefreshDatabase::class);

function teamKeyUniqueMigration(): object
{
    return require database_path('migrations/2026_12_01_210553_add_unique_team_key_index_to_shared_environment_variables_table.php');
}

/**
 * Make the CREATE UNIQUE INDEX IF NOT EXISTS of the migration fail. SQLite fails for a table with the index name.
 * PostgreSQL skips any relation with that name, so an event trigger rejects the statement there.
 */
function makeTeamKeyIndexFail(): void
{
    if (DB::getDriverName() === 'pgsql') {
        DB::statement("CREATE FUNCTION fail_create_index() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'index failed'; END $$");
        DB::statement("CREATE EVENT TRIGGER fail_create_index ON ddl_command_start WHEN TAG IN ('CREATE INDEX') EXECUTE FUNCTION fail_create_index()");

        return;
    }

    DB::statement('CREATE TABLE shared_environment_variables_team_key_unique (id integer)');
}

function addTeamVariable(Team $team, string $key, string $value, ?string $updatedAt): int
{
    return DB::table('shared_environment_variables')->insertGetId([
        'key' => $key,
        'value' => Crypt::encryptString($value),
        'type' => 'team',
        'team_id' => $team->id,
        'created_at' => $updatedAt,
        'updated_at' => $updatedAt,
    ]);
}

test('the migration keeps the newest duplicate team key and renames the other copies without losing a value', function () {
    $team = Team::factory()->create();
    $otherTeam = Team::factory()->create();
    teamKeyUniqueMigration()->down();

    $oldest = addTeamVariable($team, 'API_KEY', 'old', '2026-01-01 00:00:00');
    $newest = addTeamVariable($team, 'API_KEY', 'new', '2026-03-01 00:00:00');
    $middle = addTeamVariable($team, 'API_KEY', 'middle', '2026-02-01 00:00:00');
    $otherTeamKey = addTeamVariable($otherTeam, 'API_KEY', 'other-team', '2026-01-01 00:00:00');

    teamKeyUniqueMigration()->up();

    expect(SharedEnvironmentVariable::query()->orderBy('id')->get()->map(fn ($variable) => [$variable->id, $variable->key, $variable->value])->all())
        ->toBe([
            [$oldest, "API_KEY_DUPLICATE_{$oldest}", 'old'],
            [$newest, 'API_KEY', 'new'],
            [$middle, "API_KEY_DUPLICATE_{$middle}", 'middle'],
            [$otherTeamKey, 'API_KEY', 'other-team'],
        ]);
});

test('the migration renames a copy again when its new name matches a key that the team has already', function () {
    $team = Team::factory()->create();
    teamKeyUniqueMigration()->down();

    $older = addTeamVariable($team, 'API_KEY', 'older', '2026-01-01 00:00:00');
    $newer = addTeamVariable($team, 'API_KEY', 'newer', '2026-02-01 00:00:00');
    $existing = addTeamVariable($team, "API_KEY_DUPLICATE_{$older}", 'existing', '2026-03-01 00:00:00');

    teamKeyUniqueMigration()->up();

    expect(SharedEnvironmentVariable::query()->orderBy('id')->get()->map(fn ($variable) => [$variable->key, $variable->value])->all())
        ->toBe([
            ["API_KEY_DUPLICATE_{$older}_2", 'older'],
            ['API_KEY', 'newer'],
            ["API_KEY_DUPLICATE_{$older}", 'existing'],
        ]);
});

test('the migration finds a free name for a copy of a key with the maximum length', function () {
    $team = Team::factory()->create();
    teamKeyUniqueMigration()->down();
    $longKey = str_repeat('A', 255);

    $older = addTeamVariable($team, $longKey, 'older', '2026-01-01 00:00:00');
    addTeamVariable($team, $longKey, 'newer', '2026-02-01 00:00:00');
    $firstName = substr($longKey, 0, 255 - strlen("_DUPLICATE_{$older}"))."_DUPLICATE_{$older}";
    addTeamVariable($team, $firstName, 'existing', '2026-03-01 00:00:00');

    teamKeyUniqueMigration()->up();

    expect(DB::table('shared_environment_variables')->where('id', $older)->value('key'))
        ->toBe(substr($longKey, 0, 255 - strlen("_DUPLICATE_{$older}_2"))."_DUPLICATE_{$older}_2")
        ->toHaveLength(255);
});

test('the migration does not cut a multibyte character of a long key', function () {
    $team = Team::factory()->create();
    teamKeyUniqueMigration()->down();
    $longKey = str_repeat('é', 255);

    $older = addTeamVariable($team, $longKey, 'older', '2026-01-01 00:00:00');
    addTeamVariable($team, $longKey, 'newer', '2026-02-01 00:00:00');

    teamKeyUniqueMigration()->up();

    expect(DB::table('shared_environment_variables')->where('id', $older)->value('key'))
        ->toBe(str_repeat('é', 255 - strlen("_DUPLICATE_{$older}"))."_DUPLICATE_{$older}");
});

test('the migration can run again when the index exists already', function () {
    teamKeyUniqueMigration()->up();

    expect(Schema::hasIndex('shared_environment_variables', 'shared_environment_variables_team_key_unique', 'unique'))->toBeTrue();
});

test('the migration logs a failed index and keeps the renames instead of stopping later migrations', function () {
    $team = Team::factory()->create();
    teamKeyUniqueMigration()->down();
    makeTeamKeyIndexFail();
    Log::spy();

    $older = addTeamVariable($team, 'API_KEY', 'older', '2026-01-01 00:00:00');
    addTeamVariable($team, 'API_KEY', 'newer', '2026-02-01 00:00:00');

    teamKeyUniqueMigration()->up();

    Log::shouldHaveReceived('warning')->withArgs(fn (string $message) => $message === 'Could not add the unique index of team shared variable keys.')->once();
    expect(DB::table('shared_environment_variables')->where('team_id', $team->id)->orderBy('id')->pluck('key')->all())
        ->toBe(["API_KEY_DUPLICATE_{$older}", 'API_KEY']);
});

test('a copy without a change time does not count as the newest', function () {
    $team = Team::factory()->create();
    teamKeyUniqueMigration()->down();

    $withoutTime = addTeamVariable($team, 'API_KEY', 'without-time', null);
    $withTime = addTeamVariable($team, 'API_KEY', 'with-time', '2026-01-01 00:00:00');

    teamKeyUniqueMigration()->up();

    expect(DB::table('shared_environment_variables')->whereIn('id', [$withoutTime, $withTime])->orderBy('id')->pluck('key')->all())
        ->toBe(["API_KEY_DUPLICATE_{$withoutTime}", 'API_KEY']);
});

test('a log that cannot be written does not stop the migration', function () {
    $team = Team::factory()->create();
    teamKeyUniqueMigration()->down();
    makeTeamKeyIndexFail();
    Log::shouldReceive('warning')->andThrow(new UnexpectedValueException('Permission denied'));

    $older = addTeamVariable($team, 'API_KEY', 'older', '2026-01-01 00:00:00');
    addTeamVariable($team, 'API_KEY', 'newer', '2026-02-01 00:00:00');

    teamKeyUniqueMigration()->up();

    expect(DB::table('shared_environment_variables')->where('id', $older)->value('key'))->toBe("API_KEY_DUPLICATE_{$older}");
});

test('the database refuses a second team variable with the same key', function () {
    $team = Team::factory()->create();
    addTeamVariable($team, 'API_KEY', 'first', now()->toDateTimeString());

    expect(fn () => addTeamVariable($team, 'API_KEY', 'second', now()->toDateTimeString()))
        ->toThrow(UniqueConstraintViolationException::class);
});

test('a team variable create that loses the race to another request gets 409', function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));
    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => 'owner']);
    session(['currentTeam' => $team]);

    // Another request adds the key after the existence check and before the insert.
    $raced = false;
    DB::listen(function (QueryExecuted $query) use (&$raced, $team) {
        if ($raced || ! str_starts_with($query->sql, 'select') || ! str_contains($query->sql, 'shared_environment_variables') || ! in_array('DUP_0', $query->bindings, true)) {
            return;
        }

        $raced = true;
        addTeamVariable($team, 'DUP_0', 'from-other-request', now()->toDateTimeString());
    });

    $this->withHeaders(['Authorization' => 'Bearer '.$user->createToken('test-token', ['*'])->plainTextToken])
        ->postJson('/api/v1/team/envs', ['key' => 'DUP_0', 'value' => 'x'])
        ->assertStatus(409)
        ->assertJson(['message' => 'Environment variable already exists. Use PATCH request to update it.']);

    expect(SharedEnvironmentVariable::where('team_id', $team->id)->where('key', 'DUP_0')->pluck('value')->all())
        ->toBe(['from-other-request']);
});
