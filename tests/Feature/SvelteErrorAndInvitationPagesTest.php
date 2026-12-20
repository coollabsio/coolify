<?php

use App\Http\Middleware\HandleInertiaRequests;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\TeamInvitation;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Routing\RouteCollection;
use Illuminate\Support\Facades\Route;
use Inertia\Testing\AssertableInertia;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', null);
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], []));

    $this->user = User::factory()->create();
    $this->user->teams()->first()->update(['show_boarding' => false]);

    // Ahead of the catch-all /{any} route of routes/web.php, which matches first otherwise.
    $appRoutes = Route::getRoutes()->getRoutes();
    Route::setRoutes(new RouteCollection);
    Route::middleware(['web', 'auth'])->get('/__test-fail/{status}', function (string $status) {
        abort((int) $status, 'Lost <b>connection</b><script>alert(1)</script>');
    });
    Route::middleware(['web', 'auth'])->get('/__test-crash', function () {
        throw new RuntimeException('Database <b>timed out</b><script>alert(1)</script>');
    });
    foreach ($appRoutes as $route) {
        Route::getRoutes()->add($route);
    }
});

function inertiaVisit($test): mixed
{
    return $test->withHeaders([
        'X-Inertia' => 'true',
        'X-Requested-With' => 'XMLHttpRequest',
        'X-Inertia-Version' => (string) app(HandleInertiaRequests::class)->version(request()),
    ]);
}

it('shows the Svelte error page when an Inertia visit fails', function (int $status) {
    inertiaVisit($this->actingAs($this->user))
        ->get("/__test-fail/{$status}")
        ->assertStatus($status)
        ->assertHeader('X-Inertia', 'true')
        ->assertJsonPath('component', 'Error')
        ->assertJsonPath('props.status', $status);
})->with([403, 404, 419, 429, 503]);

it('shows the message of a bad request on the Svelte error page', function () {
    inertiaVisit($this->actingAs($this->user))
        ->get('/__test-fail/400')
        ->assertStatus(400)
        ->assertJsonPath('component', 'Error')
        ->assertJsonPath('props.message', 'Lost <b>connection</b><script>alert(1)</script>');
});

it('shows the cleaned message of a server error on the Svelte error page', function () {
    config()->set('app.debug', false);

    $response = inertiaVisit($this->actingAs($this->user))->get('/__test-crash');

    $response->assertStatus(500)->assertJsonPath('component', 'Error')->assertJsonPath('props.status', 500);
    expect($response->json('props.message'))->toContain('<b>timed out</b>')->not->toContain('<script>');
});

it('keeps the exception page of a server error in debug mode', function () {
    config()->set('app.debug', true);

    inertiaVisit($this->actingAs($this->user))
        ->get('/__test-crash')
        ->assertStatus(500)
        ->assertHeaderMissing('X-Inertia');
});

it('keeps the Blade error page on a full page load', function () {
    $this->actingAs($this->user)
        ->get('/__test-fail/404')
        ->assertNotFound()
        ->assertHeaderMissing('X-Inertia')
        ->assertSee('How did you get here?');
});

it('shows the Svelte error page on a full page load in the new interface', function (array $cookies, string $query) {
    $this->actingAs($this->user)
        ->withCookies($cookies)
        ->get('/__test-fail/404'.$query)
        ->assertNotFound()
        ->assertSee('"component":"Error"', false)
        ->assertDontSee('How did you get here?');
})->with([
    'chosen in Appearance' => [['coolify_ui_stack' => 'svelte'], ''],
    'chosen for this page' => [[], '?ui=svelte'],
]);

it('keeps the Blade error page of a Livewire update in the new interface', function () {
    $this->actingAs($this->user)
        ->withCookie('coolify_ui_stack', 'svelte')
        ->withHeaders(['X-Livewire' => 'true'])
        ->get('/__test-fail/404')
        ->assertNotFound()
        ->assertSee('How did you get here?');
});

it('keeps the JSON error of a JSON request', function () {
    $this->actingAs($this->user)
        ->getJson('/__test-fail/404')
        ->assertNotFound()
        ->assertHeaderMissing('X-Inertia')
        ->assertJsonPath('message', 'Lost <b>connection</b><script>alert(1)</script>');
});

describe('invitation page', function () {
    beforeEach(function () {
        $this->team = Team::factory()->create(['name' => 'Acme', 'show_boarding' => false]);
        $this->invitation = TeamInvitation::create([
            'team_id' => $this->team->id,
            'uuid' => 'acme-invitation',
            'email' => $this->user->email,
            'role' => 'admin',
            'link' => 'https://example.test/invitations/acme-invitation',
            'via' => 'email',
        ]);
    });

    it('opens in the new interface', function () {
        $this->actingAs($this->user)
            ->withCookie('coolify_ui_stack', 'svelte')
            ->get('/invitations/acme-invitation')
            ->assertOk()
            ->assertInertia(fn (AssertableInertia $page) => $page->component('Invitation/Accept')
                ->where('teamName', 'Acme')
                ->where('role', 'Admin')
                ->where('alreadyMember', false)
                ->where('formAction', route('team.invitation.accept', 'acme-invitation'))
                ->where('token', null));
    });

    it('tells a member of the team to dismiss the invitation', function () {
        $this->team->members()->attach($this->user, ['role' => 'member']);

        $this->actingAs($this->user)
            ->withSession(['currentTeam' => $this->user->teams()->first()])
            ->get('/invitations/acme-invitation?ui=svelte')
            ->assertOk()
            ->assertInertia(fn (AssertableInertia $page) => $page->component('Invitation/Accept')->where('alreadyMember', true));
    });

    it('opens in the classic interface by default', function () {
        $this->actingAs($this->user)
            ->get('/invitations/acme-invitation')
            ->assertOk()
            ->assertHeaderMissing('X-Inertia')
            ->assertSee('Accept invitation');
    });

    it('does not open the invitation of another user in either interface', function (?string $ui) {
        $other = User::factory()->create();
        $other->teams()->first()->update(['show_boarding' => false]);

        $this->actingAs($other)
            ->get('/invitations/acme-invitation'.($ui ? "?ui={$ui}" : ''))
            ->assertStatus(400);
    })->with(['classic' => [null], 'new' => ['svelte']]);
});
