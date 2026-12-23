<?php

namespace App\Http\Controllers\Web\Resource;

use App\Actions\Application\DeployStaticArchiveVersion;
use App\Http\Controllers\Controller;
use App\Models\Application;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;

/**
 * The "Site archive" upload of the Svelte application General section (components/static-archive/
 * StaticArchiveUpload.svelte): Livewire Project\Application\General::prepareS3ArchiveUpload() and deployUpload().
 * The chunks of an upload to Coolify go to the route `upload.static-archive` (UploadController).
 */
class StaticArchiveVersionController extends Controller
{
    public static function routes(): void
    {
        Route::post('/general/archive/prepare-s3', [self::class, 'prepareS3'])->name('project.application.general.archive.prepare-s3');
        Route::post('/general/archive/deploy', [self::class, 'deploy'])->name('project.application.general.archive.deploy');
    }

    /**
     * prepareS3ArchiveUpload(): a presigned URL for a new version.
     */
    public function prepareS3(Request $request): JsonResponse
    {
        $application = $this->application($request);
        try {
            return response()->json(DeployStaticArchiveVersion::prepareS3Upload($request->user(), $application));
        } catch (AuthorizationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
    }

    /**
     * deployUpload(): deploys the staged upload, then the client opens the deployment.
     */
    public function deploy(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $uploadId = $request->validate(['uploadId' => ['required', 'string', 'max:255']])['uploadId'];
        try {
            $result = DeployStaticArchiveVersion::run($request->user(), $application, $uploadId);
        } catch (AuthorizationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
        if (blank($result['deployment_uuid'])) {
            return SectionResponse::error(e($result['message'] ?? 'The deployment could not be queued.'));
        }

        return response()->json(['redirect' => DeployStaticArchiveVersion::deploymentUrl($application, $result['deployment_uuid'])]);
    }

    /**
     * The application of the page, after `update` and `deploy` on it (DeployStaticArchiveVersion checks them again).
     */
    private function application(Request $request): Application
    {
        try {
            $application = ConfigurationResource::fromRequest($request)->resource;
        } catch (ModelNotFoundException) {
            abort(404);
        }
        abort_unless($application instanceof Application, 404);
        $this->authorize('update', $application);
        $this->authorize('deploy', $application);

        return $application;
    }
}
