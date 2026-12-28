<?php

use App\Models\InstanceSettings;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\Hash;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    $this->user = User::factory()->create(['password' => Hash::make('Old-Password-123!')]);
    $this->user->teams()->first()->update(['show_boarding' => false]);
    $this->post('/login', ['email' => $this->user->email, 'password' => 'Old-Password-123!']);
    $this->storedSession = session()->all();

    // Each request of a real browser starts without the session and the user of the request before it.
    session()->flush();
    Auth::forgetGuards();
});

it('rejects a session that a slow request writes back after the password change', function () {
    User::find($this->user->id)->update(['password' => Hash::make('New-Password-123!')]);

    $this->withSession($this->storedSession)->get('/profile')->assertRedirect('/login');

    $this->assertGuest();
});

it('keeps a session signed in while the password stays the same', function () {
    User::find($this->user->id)->update(['name' => 'New name']);

    $this->withSession($this->storedSession)->get('/profile')->assertOk();
});
