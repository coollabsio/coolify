<?php

use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

it('shows the installed release once after an upgrade and opens the changelog', function () {
    config()->set('app.maintenance.store', 'array');
    config()->set('constants.coolify.version', '4.8.0');
    config()->set('announcements', [
        '4.8.0' => ['title' => 'Initial release', 'body' => 'Already installed.'],
        '4.8.2' => ['title' => 'Faster builds', 'body' => 'Builds now reuse cached layers.'],
        '4.8.3' => ['title' => 'New logs', 'body' => 'Search your deployment logs.'],
    ]);
    seedBrowserResourceStack();

    $page = visit('/login')
        ->fill('email', 'test@example.com')
        ->fill('password', 'password')
        ->click('Login')
        ->assertSee('Dashboard')
        ->assertDontSee('Initial release');

    config()->set('constants.coolify.version', '4.8.1');
    $page->refresh()->assertSee('Dashboard')->assertDontSee('Got it');

    config()->set('constants.coolify.version', '4.8.2');
    $page->refresh()->assertSee('Faster builds')
        ->assertSee('Builds now reuse cached layers.')
        ->screenshot(filename: 'release-announcement')
        ->click('Got it')->assertDontSee('Faster builds')
        ->refresh()->assertSee('Dashboard')->assertDontSee('Faster builds');

    config()->set('constants.coolify.version', '4.8.3');
    $page->refresh()->assertSee('New logs')
        ->click('View full changelog')
        ->assertSee('Product updates, fixes, and improvements.')
        ->refresh()->assertSee('Dashboard')->assertDontSee('New logs')
        ->assertNoJavaScriptErrors()
        ->screenshot(filename: 'release-announcement-dismissed');

    $this->assertDatabaseMissing('user_changelog_reads', ['user_id' => 0, 'release_tag' => 'v4.8.2']);
    $this->assertDatabaseMissing('user_changelog_reads', ['user_id' => 0, 'release_tag' => 'v4.8.3']);
});
