<?php

use App\Livewire\Project\Shared\Tags as TagsComponent;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Database\QueryException;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    config([
        'cache.default' => 'array',
        'session.driver' => 'array',
        'queue.default' => 'sync',
        'app.maintenance.driver' => 'file',
    ]);

    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);

    session(['currentTeam' => $this->team]);

    $this->token = $this->user->createToken('test-token', ['*']);
    $this->bearerToken = $this->token->plainTextToken;

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->first();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);

    $this->application = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ]);
});

function tagApiAuthHeaders($bearerToken): array
{
    return [
        'Authorization' => 'Bearer '.$bearerToken,
        'Content-Type' => 'application/json',
    ];
}

describe('GET /api/v1/tags', function () {
    test('returns all tags for current team', function () {
        Tag::create(['name' => 'production', 'team_id' => $this->team->id]);
        Tag::create(['name' => 'staging', 'team_id' => $this->team->id]);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->getJson('/api/v1/tags');

        $response->assertOk();
        $response->assertJsonCount(2);
        $response->assertJsonFragment(['name' => 'production']);
        $response->assertJsonFragment(['name' => 'staging']);
    });

    test('returns empty array when no tags exist', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->getJson('/api/v1/tags');

        $response->assertOk();
        $response->assertJsonCount(0);
    });

    test('does not return tags from other teams', function () {
        $otherTeam = Team::factory()->create();
        Tag::create(['name' => 'other-team-tag', 'team_id' => $otherTeam->id]);
        Tag::create(['name' => 'my-tag', 'team_id' => $this->team->id]);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->getJson('/api/v1/tags');

        $response->assertOk();
        $response->assertJsonCount(1);
        $response->assertJsonFragment(['name' => 'my-tag']);
        $response->assertJsonMissing(['name' => 'other-team-tag']);
    });
});

describe('POST /api/v1/tags', function () {
    test('creates a tag for the current team', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson('/api/v1/tags', [
                'name' => 'Production',
            ]);

        $response->assertCreated()
            ->assertJsonFragment(['name' => 'production'])
            ->assertJsonStructure(['uuid', 'name', 'created_at', 'updated_at']);

        expect(Tag::where('team_id', $this->team->id)->where('name', 'production')->exists())->toBeTrue();
    });

    test('rejects duplicate tag names for the team', function () {
        Tag::create(['name' => 'production', 'team_id' => $this->team->id]);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson('/api/v1/tags', [
                'name' => 'production',
            ]);

        $response->assertStatus(409);
    });

    test('rejects unknown fields', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson('/api/v1/tags', [
                'name' => 'valid-tag',
                'unexpected' => 'value',
            ]);

        $response->assertUnprocessable();
        $response->assertJsonValidationErrors(['unexpected']);
    });

    test('rejects create requests from non-admin team members', function () {
        $member = User::factory()->create();
        $this->team->members()->attach($member->id, ['role' => 'member']);
        session(['currentTeam' => $this->team]);
        $memberToken = $member->createToken('member-token', ['*'])->plainTextToken;

        $response = $this->withHeaders(tagApiAuthHeaders($memberToken))
            ->postJson('/api/v1/tags', [
                'name' => 'member-tag',
            ]);

        $response->assertForbidden();
        expect(Tag::where('team_id', $this->team->id)->where('name', 'member-tag')->exists())->toBeFalse();
    });
});

describe('PATCH /api/v1/tags/{uuid}', function () {
    test('renames a team tag', function () {
        $tag = Tag::create(['name' => 'old-name', 'team_id' => $this->team->id]);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->patchJson("/api/v1/tags/{$tag->uuid}", [
                'name' => 'New-Name',
            ]);

        $response->assertOk()
            ->assertJsonFragment(['uuid' => $tag->uuid, 'name' => 'new-name']);

        expect($tag->fresh()->name)->toBe('new-name');
    });

    test('does not rename tags from another team', function () {
        $otherTeam = Team::factory()->create();
        $tag = Tag::create(['name' => 'other-tag', 'team_id' => $otherTeam->id]);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->patchJson("/api/v1/tags/{$tag->uuid}", [
                'name' => 'stolen',
            ]);

        $response->assertNotFound();
        expect($tag->fresh()->name)->toBe('other-tag');
    });

    test('rejects renaming to an existing team tag name', function () {
        Tag::create(['name' => 'taken', 'team_id' => $this->team->id]);
        $tag = Tag::create(['name' => 'rename-me', 'team_id' => $this->team->id]);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->patchJson("/api/v1/tags/{$tag->uuid}", [
                'name' => 'taken',
            ]);

        $response->assertStatus(409);
    });
});

describe('DELETE /api/v1/tags/{uuid}', function () {
    test('deletes a tag and detaches it from resources', function () {
        $tag = Tag::create(['name' => 'to-delete', 'team_id' => $this->team->id]);
        $this->application->tags()->attach($tag->id);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->deleteJson("/api/v1/tags/{$tag->uuid}");

        $response->assertOk()
            ->assertJson(['message' => 'Tag deleted.']);

        expect(Tag::find($tag->id))->toBeNull()
            ->and($this->application->tags()->count())->toBe(0);
    });

    test('does not delete tags from another team', function () {
        $otherTeam = Team::factory()->create();
        $tag = Tag::create(['name' => 'other-team-tag', 'team_id' => $otherTeam->id]);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->deleteJson("/api/v1/tags/{$tag->uuid}");

        $response->assertNotFound();
        expect(Tag::find($tag->id))->not->toBeNull();
    });

    test('rejects delete requests from non-admin team members', function () {
        $tag = Tag::create(['name' => 'protected', 'team_id' => $this->team->id]);
        $member = User::factory()->create();
        $this->team->members()->attach($member->id, ['role' => 'member']);
        session(['currentTeam' => $this->team]);
        $memberToken = $member->createToken('member-token', ['*'])->plainTextToken;

        $response = $this->withHeaders(tagApiAuthHeaders($memberToken))
            ->deleteJson("/api/v1/tags/{$tag->uuid}");

        $response->assertForbidden();
        expect(Tag::find($tag->id))->not->toBeNull();
    });
});

describe('GET /api/v1/applications/{uuid}/tags', function () {
    test('returns tags for an application', function () {
        $tag = Tag::create(['name' => 'production', 'team_id' => $this->team->id]);
        $this->application->tags()->attach($tag->id);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->getJson("/api/v1/applications/{$this->application->uuid}/tags");

        $response->assertOk();
        $response->assertJsonCount(1);
        $response->assertJsonFragment(['name' => 'production']);
    });

    test('returns 404 for non-existent application', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->getJson('/api/v1/applications/non-existent-uuid/tags');

        $response->assertNotFound();
    });

    test('returns empty array when application has no tags', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->getJson("/api/v1/applications/{$this->application->uuid}/tags");

        $response->assertOk();
        $response->assertJsonCount(0);
    });
});

describe('POST /api/v1/applications/{uuid}/tags', function () {
    test('adds a single tag via tag_name', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson("/api/v1/applications/{$this->application->uuid}/tags", [
                'tag_name' => 'production',
            ]);

        $response->assertCreated();
        $response->assertJsonCount(1);
        $response->assertJsonFragment(['name' => 'production']);

        expect($this->application->tags()->count())->toBe(1);
    });

    test('adds multiple tags via tag_names array', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson("/api/v1/applications/{$this->application->uuid}/tags", [
                'tag_names' => ['production', 'frontend'],
            ]);

        $response->assertCreated();
        $response->assertJsonCount(2);

        expect($this->application->tags()->count())->toBe(2);
    });

    test('reuses existing team tag instead of creating duplicate', function () {
        Tag::create(['name' => 'production', 'team_id' => $this->team->id]);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson("/api/v1/applications/{$this->application->uuid}/tags", [
                'tag_name' => 'production',
            ]);

        $response->assertCreated();
        expect(Tag::where('team_id', $this->team->id)->where('name', 'production')->count())->toBe(1);
    });

    test('rejects tag_name shorter than 2 characters', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson("/api/v1/applications/{$this->application->uuid}/tags", [
                'tag_name' => 'x',
            ]);

        $response->assertUnprocessable();
    });

    test('rejects both tag_name and tag_names provided simultaneously', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson("/api/v1/applications/{$this->application->uuid}/tags", [
                'tag_name' => 'production',
                'tag_names' => ['staging'],
            ]);

        $response->assertUnprocessable();
        $response->assertJsonFragment(['tag_name' => ['Provide either tag_name or tag_names, not both.']]);
    });

    test('skips duplicate tag already on resource', function () {
        $tag = Tag::create(['name' => 'production', 'team_id' => $this->team->id]);
        $this->application->tags()->attach($tag->id);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson("/api/v1/applications/{$this->application->uuid}/tags", [
                'tag_name' => 'production',
            ]);

        $response->assertCreated();
        expect($this->application->tags()->count())->toBe(1);
    });

    test('returns 404 for non-existent application', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson('/api/v1/applications/non-existent-uuid/tags', [
                'tag_name' => 'production',
            ]);

        $response->assertNotFound();
    });
});

describe('DELETE /api/v1/applications/{uuid}/tags/{tag_uuid}', function () {
    test('removes tag from application', function () {
        $tag = Tag::create(['name' => 'production', 'team_id' => $this->team->id]);
        $this->application->tags()->attach($tag->id);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->deleteJson("/api/v1/applications/{$this->application->uuid}/tags/{$tag->uuid}");

        $response->assertOk();
        expect($this->application->tags()->count())->toBe(0);
    });

    test('keeps the tag after its last resource is removed', function () {
        $tag = Tag::create(['name' => 'production', 'team_id' => $this->team->id]);
        $this->application->tags()->attach($tag->id);

        $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->deleteJson("/api/v1/applications/{$this->application->uuid}/tags/{$tag->uuid}");

        // Tags can exist without resources; delete them with DELETE /api/v1/tags/{uuid}.
        expect(Tag::find($tag->id))->not->toBeNull();
    });

    test('returns 404 when deleting a tag that is not attached to the application', function () {
        $tag = Tag::create(['name' => 'production', 'team_id' => $this->team->id]);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->deleteJson("/api/v1/applications/{$this->application->uuid}/tags/{$tag->uuid}");

        $response->assertNotFound();
        expect(Tag::find($tag->id))->not->toBeNull();
    });

    test('keeps tag if still used by other resources', function () {
        $tag = Tag::create(['name' => 'production', 'team_id' => $this->team->id]);
        $this->application->tags()->attach($tag->id);

        $otherApp = Application::factory()->create([
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
        ]);
        $otherApp->tags()->attach($tag->id);

        $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->deleteJson("/api/v1/applications/{$this->application->uuid}/tags/{$tag->uuid}");

        expect(Tag::find($tag->id))->not->toBeNull();
    });

    test('returns 404 for non-existent tag', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->deleteJson("/api/v1/applications/{$this->application->uuid}/tags/non-existent-uuid");

        $response->assertNotFound();
    });
});

describe('GET /api/v1/databases/{uuid}/tags', function () {
    test('returns tags for a database', function () {
        $database = StandalonePostgresql::create([
            'name' => 'test-pg',
            'postgres_password' => 'testpassword',
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
        ]);

        $tag = Tag::create(['name' => 'database-tag', 'team_id' => $this->team->id]);
        $database->tags()->attach($tag->id);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->getJson("/api/v1/databases/{$database->uuid}/tags");

        $response->assertOk();
        $response->assertJsonCount(1);
        $response->assertJsonFragment(['name' => 'database-tag']);
    });
});

describe('POST /api/v1/databases/{uuid}/tags', function () {
    test('adds tag to database', function () {
        $database = StandalonePostgresql::create([
            'name' => 'test-pg',
            'postgres_password' => 'testpassword',
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
        ]);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson("/api/v1/databases/{$database->uuid}/tags", [
                'tag_name' => 'database-tag',
            ]);

        $response->assertCreated();
        expect($database->tags()->count())->toBe(1);
    });
});

describe('DELETE /api/v1/databases/{uuid}/tags/{tag_uuid}', function () {
    test('removes tag from database', function () {
        $database = StandalonePostgresql::create([
            'name' => 'test-pg',
            'postgres_password' => 'testpassword',
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
        ]);

        $tag = Tag::create(['name' => 'database-tag', 'team_id' => $this->team->id]);
        $database->tags()->attach($tag->id);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->deleteJson("/api/v1/databases/{$database->uuid}/tags/{$tag->uuid}");

        $response->assertOk();
        expect($database->tags()->count())->toBe(0);
    });
});

describe('GET /api/v1/services/{uuid}/tags', function () {
    test('returns tags for a service', function () {
        $service = Service::factory()->create([
            'server_id' => $this->server->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
            'environment_id' => $this->environment->id,
        ]);

        $tag = Tag::create(['name' => 'service-tag', 'team_id' => $this->team->id]);
        $service->tags()->attach($tag->id);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->getJson("/api/v1/services/{$service->uuid}/tags");

        $response->assertOk();
        $response->assertJsonCount(1);
        $response->assertJsonFragment(['name' => 'service-tag']);
    });
});

describe('POST /api/v1/services/{uuid}/tags', function () {
    test('adds tag to service', function () {
        $service = Service::factory()->create([
            'server_id' => $this->server->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
            'environment_id' => $this->environment->id,
        ]);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson("/api/v1/services/{$service->uuid}/tags", [
                'tag_name' => 'service-tag',
            ]);

        $response->assertCreated();
        expect($service->tags()->count())->toBe(1);
    });
});

describe('DELETE /api/v1/services/{uuid}/tags/{tag_uuid}', function () {
    test('removes tag from service', function () {
        $service = Service::factory()->create([
            'server_id' => $this->server->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
            'environment_id' => $this->environment->id,
        ]);

        $tag = Tag::create(['name' => 'service-tag', 'team_id' => $this->team->id]);
        $service->tags()->attach($tag->id);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->deleteJson("/api/v1/services/{$service->uuid}/tags/{$tag->uuid}");

        $response->assertOk();
        expect($service->tags()->count())->toBe(0);
    });
});

describe('Resource creation tags', function () {
    test('adds tags while creating a public application', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson('/api/v1/applications/public', [
                'project_uuid' => $this->project->uuid,
                'environment_uuid' => $this->environment->uuid,
                'server_uuid' => $this->server->uuid,
                'git_repository' => 'https://gitlab.com/coolify/test-static-app',
                'git_branch' => 'main',
                'build_pack' => 'static',
                'ports_exposes' => '80',
                'autogenerate_domain' => false,
                'tags' => ['production', 'frontend'],
            ]);

        $response->assertSuccessful();

        $application = Application::whereUuid($response->json('uuid'))->firstOrFail();

        expect($application->tags()->pluck('name')->sort()->values()->all())
            ->toBe(['frontend', 'production']);
    });

    test('adds tags while creating a postgresql database', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson('/api/v1/databases/postgresql', [
                'server_uuid' => $this->server->uuid,
                'project_uuid' => $this->project->uuid,
                'environment_uuid' => $this->environment->uuid,
                'instant_deploy' => false,
                'tags' => ['database', 'production'],
            ]);

        $response->assertSuccessful();

        $database = StandalonePostgresql::whereUuid($response->json('uuid'))->firstOrFail();

        expect($database->tags()->pluck('name')->sort()->values()->all())
            ->toBe(['database', 'production']);
    });

    test('adds tags while creating a docker compose service', function () {
        $compose = base64_encode(<<<'YAML'
services:
  nginx:
    image: nginx:alpine
YAML);

        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson('/api/v1/services', [
                'server_uuid' => $this->server->uuid,
                'project_uuid' => $this->project->uuid,
                'environment_uuid' => $this->environment->uuid,
                'docker_compose_raw' => $compose,
                'instant_deploy' => false,
                'tags' => ['service', 'production'],
            ]);

        $response->assertCreated();

        $service = Service::whereUuid($response->json('uuid'))->firstOrFail();

        expect($service->tags()->pluck('name')->sort()->values()->all())
            ->toBe(['production', 'service']);
    });

    test('rejects creation tags that are too short after sanitization', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson('/api/v1/databases/postgresql', [
                'server_uuid' => $this->server->uuid,
                'project_uuid' => $this->project->uuid,
                'environment_uuid' => $this->environment->uuid,
                'instant_deploy' => false,
                'tags' => ['<b>x</b>'],
            ]);

        $response->assertUnprocessable();
    });
});

describe('Tag name sanitization', function () {
    test('strips HTML tags from tag names', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson("/api/v1/applications/{$this->application->uuid}/tags", [
                'tag_name' => '<script>alert("xss")</script>production',
            ]);

        $response->assertCreated();
        $response->assertJsonFragment(['name' => 'alert("xss")production']);
        $response->assertJsonMissing(['name' => '<script>']);
    });

    test('lowercases tag names', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson("/api/v1/applications/{$this->application->uuid}/tags", [
                'tag_name' => 'Production',
            ]);

        $response->assertCreated();
        $response->assertJsonFragment(['name' => 'production']);
    });

    test('rejects tag names that are too short after sanitization', function () {
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->postJson("/api/v1/applications/{$this->application->uuid}/tags", [
                'tag_name' => '<b>x</b>',
            ]);

        $response->assertUnprocessable();
        expect($this->application->tags()->count())->toBe(0);
    });
});

describe('Tag uniqueness', function () {
    test('prevents duplicate tag names per team at the database level', function () {
        Tag::create(['name' => 'production', 'team_id' => $this->team->id]);

        expect(fn () => Tag::create(['name' => 'production', 'team_id' => $this->team->id]))
            ->toThrow(QueryException::class);
    });
});

describe('Tag cleanup across resource types', function () {
    test('does not delete a tag still attached to a database when removed from an application in the UI', function () {
        $this->actingAs($this->user);

        $database = StandalonePostgresql::create([
            'name' => 'test-pg',
            'postgres_password' => 'testpassword',
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
        ]);

        $tag = Tag::create(['name' => 'shared-tag', 'team_id' => $this->team->id]);
        $this->application->tags()->attach($tag->id);
        $database->tags()->attach($tag->id);

        Livewire::test(TagsComponent::class, ['resource' => $this->application])
            ->call('deleteTag', (string) $tag->id);

        expect(Tag::find($tag->id))->not->toBeNull()
            ->and($database->tags()->count())->toBe(1);
    });
});

describe('Cross-resource tag isolation', function () {
    test('cannot delete tag via wrong resource', function () {
        $tag = Tag::create(['name' => 'shared-tag', 'team_id' => $this->team->id]);

        $otherApp = Application::factory()->create([
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
        ]);
        $otherApp->tags()->attach($tag->id);

        // Tag is not attached to $this->application, but we try to delete via it
        $response = $this->withHeaders(tagApiAuthHeaders($this->bearerToken))
            ->deleteJson("/api/v1/applications/{$this->application->uuid}/tags/{$tag->uuid}");

        $response->assertNotFound();
        // Tag should still exist on the other app (detach on non-attached is a no-op)
        expect($otherApp->tags()->count())->toBe(1);
        // Tag should NOT be garbage-collected since otherApp still uses it
        expect(Tag::find($tag->id))->not->toBeNull();
    });
});

describe('New team tags through a resource', function () {
    beforeEach(function () {
        $tag = Tag::create(['name' => 'production', 'team_id' => $this->team->id]);
        $source = Application::factory()->create(['environment_id' => $this->environment->id]);
        $source->tags()->attach($tag);

        // Write on the project, not on the whole team: may tag its resources, may not create team tags.
        $this->projectWriter = User::factory()->create();
        $this->team->members()->attach($this->projectWriter->id, ['role' => 'member', 'access' => json_encode([
            ['scope' => 'project', 'uuid' => $this->project->uuid, 'levels' => ['write']],
        ])]);
        $token = $this->projectWriter->createToken('project-writer', ['read', 'write'], null, $this->team->id);
        $token->accessToken->forceFill(['scopes' => [['scope' => 'project', 'uuid' => $this->project->uuid]]])->save();
        $this->projectWriterToken = $token->plainTextToken;
    });

    test('hidden and missing tags give the same denial before any link is added', function () {
        $other = Team::factory()->create();
        $other->members()->attach($this->projectWriter->id, ['role' => 'owner']);
        Tag::create(['name' => 'foreign', 'team_id' => $other->id]);
        $hidden = Tag::create(['name' => 'hidden', 'team_id' => $this->team->id]);
        $project = Project::factory()->create(['team_id' => $this->team->id]);
        $environment = Environment::factory()->create(['project_id' => $project->id]);
        Application::factory()->create(['environment_id' => $environment->id])->tags()->attach($hidden);

        $url = "/api/v1/applications/{$this->application->uuid}/tags";
        $this->withToken($this->projectWriterToken);
        $denied = ['message' => 'You are not authorized to perform this action.', 'error' => 'Unauthorized'];
        foreach (['missing', 'foreign', 'hidden'] as $name) {
            $this->postJson($url, ['tag_names' => ['production', $name]])->assertForbidden()->assertExactJson($denied);
        }
        expect($this->application->tags()->count())->toBe(0);
    });

    test('a hidden tag cannot be selected when creating an application', function () {
        Tag::create(['name' => 'hidden', 'team_id' => $this->team->id]);
        $this->withToken($this->projectWriterToken)->postJson('/api/v1/applications/public', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'server_uuid' => $this->server->uuid,
            'git_repository' => 'https://gitlab.com/coolify/test-static-app',
            'git_branch' => 'main',
            'build_pack' => 'static',
            'ports_exposes' => '80',
            'autogenerate_domain' => false,
            'tags' => ['hidden'],
        ])->assertForbidden();
    });

    test('member without team-wide write attaches an existing team tag', function () {
        $this->withHeaders(tagApiAuthHeaders($this->projectWriterToken))
            ->postJson("/api/v1/applications/{$this->application->uuid}/tags", ['tag_name' => 'production'])
            ->assertCreated();

        expect($this->application->tags()->pluck('name')->all())->toBe(['production']);
    });

    test('member without team-wide write cannot create a team tag on a resource', function (array $payload) {
        $this->withHeaders(tagApiAuthHeaders($this->projectWriterToken))
            ->postJson("/api/v1/applications/{$this->application->uuid}/tags", $payload)
            ->assertForbidden();

        expect(Tag::where('team_id', $this->team->id)->pluck('name')->all())->toBe(['production'])
            ->and($this->application->tags()->count())->toBe(0);
    })->with([
        'tag_name' => [['tag_name' => 'from-resource']],
        'tag_names with an existing tag' => [['tag_names' => ['production', 'from-resource']]],
    ]);

    test('member without team-wide write creates a resource with existing team tags only', function () {
        $payload = [
            'server_uuid' => $this->server->uuid,
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'instant_deploy' => false,
        ];

        $this->withHeaders(tagApiAuthHeaders($this->projectWriterToken))
            ->postJson('/api/v1/databases/postgresql', [...$payload, 'tags' => ['production', 'from-create']])
            ->assertForbidden();

        expect(Tag::where('team_id', $this->team->id)->pluck('name')->all())->toBe(['production'])
            ->and(StandalonePostgresql::count())->toBe(0);

        $response = $this->withHeaders(tagApiAuthHeaders($this->projectWriterToken))
            ->postJson('/api/v1/databases/postgresql', [...$payload, 'tags' => ['production']]);

        $response->assertSuccessful();
        expect(StandalonePostgresql::whereUuid($response->json('uuid'))->firstOrFail()->tags()->pluck('name')->all())
            ->toBe(['production']);
    });

    test('member without team-wide write cannot create team tags with a new application or service', function () {
        $this->withHeaders(tagApiAuthHeaders($this->projectWriterToken))
            ->postJson('/api/v1/applications/public', [
                'project_uuid' => $this->project->uuid,
                'environment_uuid' => $this->environment->uuid,
                'server_uuid' => $this->server->uuid,
                'git_repository' => 'https://gitlab.com/coolify/test-static-app',
                'git_branch' => 'main',
                'build_pack' => 'static',
                'ports_exposes' => '80',
                'autogenerate_domain' => false,
                'tags' => ['from-create'],
            ])
            ->assertForbidden();

        $this->withHeaders(tagApiAuthHeaders($this->projectWriterToken))
            ->postJson('/api/v1/services', [
                'server_uuid' => $this->server->uuid,
                'project_uuid' => $this->project->uuid,
                'environment_uuid' => $this->environment->uuid,
                'docker_compose_raw' => base64_encode("services:\n  nginx:\n    image: nginx:alpine\n"),
                'instant_deploy' => false,
                'tags' => ['from-create'],
            ])
            ->assertForbidden();

        expect(Tag::where('team_id', $this->team->id)->pluck('name')->all())->toBe(['production'])
            ->and(Application::count())->toBe(2)
            ->and(Service::count())->toBe(0);
    });
});

test('only visible legacy names can contain spaces', function () {
    $legacy = Tag::create(['team_id' => $this->team->id, 'name' => 'old name']);
    $url = "/api/v1/applications/{$this->application->uuid}/tags";
    $this->withToken($this->bearerToken)->postJson($url, ['tag_name' => 'old name'])->assertCreated();
    expect($this->application->tags()->first()->id)->toBe($legacy->id);
    $this->postJson($url, ['tag_name' => "new\tname"])->assertUnprocessable()
        ->assertJsonPath('errors.tag_name.0', 'A tag name cannot contain spaces.');
});

test('team tag names cannot contain spaces', function () {
    $this->withToken($this->bearerToken)->postJson('/api/v1/tags', ['name' => 'new name'])
        ->assertUnprocessable()->assertJsonPath('errors.name.0', 'A tag name cannot contain spaces.');
});

test('attachment rejects a new name over 255 characters', function () {
    $this->withToken($this->bearerToken)->postJson("/api/v1/applications/{$this->application->uuid}/tags", ['tag_name' => str_repeat('a', 256)])
        ->assertUnprocessable()->assertJsonPath('errors.tag_name.0', 'A tag name cannot exceed 255 characters.');
});
