<?php

namespace App\Http\Controllers\Web\ImageScan;

use App\Http\Controllers\Controller;
use App\Models\Team;
use App\Support\TeamLayout;
use Illuminate\Http\RedirectResponse;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) versions of the image scanning settings pages: Team > Image Scanning
 * (Livewire\ImageScan\TeamImageScanning) and Settings > Image Scanning (Livewire\ImageScan\InstanceImageScanning).
 * Both render components/image-scan/ScanSettings.svelte, whose changes go to ScanSettingsController.
 */
class ImageScanningSettingsController extends Controller
{
    /**
     * Like TeamImageScanning::mount(): the session team, for a member of it (route middleware access.team-wide).
     * Members see the values; users with team-wide write edit them (ScanSettingsScope).
     */
    public function team(): Response
    {
        $team = currentTeam();
        abort_unless($team instanceof Team && auth()->user()->teams->contains('id', $team->id), 403);

        return Inertia::render('Team/ImageScanning', [
            'title' => 'Team Image Scanning | Coolify',
            'teamLayout' => TeamLayout::props(auth()->user(), $team),
            'scanSettings' => ScanSettingsController::props('team', (string) $team->id),
        ]);
    }

    /**
     * Like InstanceImageScanning::mount(): only an instance admin; others go to the dashboard.
     */
    public function instance(): Response|RedirectResponse
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }

        return Inertia::render('Settings/ImageScanning', [
            'title' => 'Image Scanning | Coolify',
            'scanSettings' => ScanSettingsController::props('instance', null),
        ]);
    }
}
