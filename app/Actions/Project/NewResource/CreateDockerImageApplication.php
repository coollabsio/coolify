<?php

namespace App\Actions\Project\NewResource;

use App\Models\Application;
use App\Models\Environment;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Services\Dns\ResourceDnsRecords;
use App\Services\DockerImageParser;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Docker Image" form of the "New resource" page. Livewire\Project\New\DockerImage and its Svelte version
 * (Web\Project\ResourceCreateController) use this action. The caller validates the fields and authorizes the user.
 */
class CreateDockerImageApplication
{
    use AsAction;

    public function handle(string $imageName, string $imageTag, string $imageSha256, Environment $environment, StandaloneDocker|SwarmDocker $destination): Application
    {
        // Parse using DockerImageParser to normalize the image reference
        $parser = new DockerImageParser;
        $parser->parse(self::imageReference($imageName, $imageTag, $imageSha256));

        // Append @sha256 to image name if using digest and not already present
        $registryImageName = $parser->getFullImageNameWithoutTag();
        if ($parser->isImageHash() && ! str_ends_with($registryImageName, '@sha256')) {
            $registryImageName .= '@sha256';
        }

        // Determine the image tag based on whether it's a hash or regular tag
        $registryImageTag = $parser->isImageHash() ? 'sha256-'.$parser->getTag() : $parser->getTag();

        $application = new Application([
            'name' => 'docker-image-'.new_public_id(),
            'repository_project_id' => 0,
            'git_repository' => 'coollabsio/coolify',
            'git_branch' => 'main',
            'build_pack' => 'dockerimage',
            'ports_exposes' => 80,
            'docker_registry_image_name' => $registryImageName,
            'docker_registry_image_tag' => $registryImageTag,
            'environment_id' => $environment->id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
            'health_check_enabled' => false,
        ]);
        $application->save();

        $fqdn = generateUrl(server: $destination->server, random: $application->uuid);
        $application->update([
            'name' => 'docker-image-'.$application->uuid,
            'fqdn' => $fqdn,
        ]);
        app(ResourceDnsRecords::class)->queueAutomaticRecords($application, []);

        return $application;
    }

    /**
     * The complete image reference of the form fields: the digest wins over the tag, and the default tag is latest.
     */
    public static function imageReference(string $imageName, string $imageTag, string $imageSha256): string
    {
        if ($imageSha256) {
            // Strip 'sha256:' prefix if user pasted it
            return $imageName.'@sha256:'.preg_replace('/^sha256:/i', '', trim($imageSha256));
        }

        return $imageName.':'.($imageTag ?: 'latest');
    }

    /**
     * Splits a pasted complete image reference (nginx:stable@sha256:…, ghcr.io/user/app:v1.2.3) into the image name,
     * the tag, and the digest, when the tag and digest fields are empty (Livewire DockerImage::updatedImageName()).
     *
     * @return array{imageName: string, imageTag: string, imageSha256: string}
     */
    public static function splitReference(string $imageName, string $imageTag, string $imageSha256): array
    {
        $fields = ['imageName' => $imageName, 'imageTag' => $imageTag, 'imageSha256' => $imageSha256];
        if (empty($imageName) || ! empty($imageTag) || ! empty($imageSha256)) {
            return $fields;
        }
        if (! str_contains($imageName, ':') && ! str_contains($imageName, '@')) {
            return $fields;
        }

        try {
            $parser = new DockerImageParser;
            $parser->parse($imageName);
            $baseImageName = $parser->getFullImageNameWithoutTag();
            if ($baseImageName !== $imageName) {
                if ($parser->isImageHash()) {
                    $fields['imageSha256'] = $parser->getTag();
                    $fields['imageTag'] = '';
                } elseif ($parser->getTag() !== 'latest' || str_contains($imageName, ':')) {
                    $fields['imageTag'] = $parser->getTag();
                    $fields['imageSha256'] = '';
                }
                $fields['imageName'] = $baseImageName;
            }
        } catch (\Exception $e) {
            // If parsing fails, leave the image name as-is. The validation of the submit shows the error.
        }

        return $fields;
    }
}
