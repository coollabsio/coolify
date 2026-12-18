// The build configuration of the Git application forms (the build pack, port, static output, directories) and the
// Smart Scan state of App\Traits\HasRepositoryDetection, kept in the browser. Each method is the Livewire method or
// updated hook of the same name.
import { toast } from '@/lib/toast';
import { showToast, type FieldErrors } from './api';
import type { FlashToast } from '@/lib/toast';

export type Detection = {
    skipped?: boolean;
    failed: boolean;
    dockerfiles: string[];
    dockerComposeFiles: string[];
    dockerfilePorts: Record<string, number | null>;
    suggestedBuildPack: string | null;
    envFiles: Record<string, Record<string, string>>;
    toast?: FlashToast;
    errors?: FieldErrors;
};

export const BUILD_PACKS = [
    { value: 'railpack', label: 'Railpack' },
    { value: 'nixpacks', label: 'Nixpacks (deprecated)' },
    { value: 'static', label: 'Static' },
    { value: 'dockerfile', label: 'Dockerfile' },
    { value: 'dockercompose', label: 'Docker Compose' },
];

export class RepositoryForm {
    build_pack = $state('railpack');
    port = $state<number | string>(3000);
    isStatic = $state(false);
    publish_directory = $state<string | null>(null);
    base_directory = $state<string>('/');
    docker_compose_location = $state<string>('/docker-compose.yaml');
    show_is_static = $state(true);

    detectionRan = $state(false);
    detectionFailed = $state(false);
    scanning = $state(false);
    suggestedBuildPack = $state<string | null>(null);
    detectedDockerfiles = $state<string[]>([]);
    detectedDockerComposeFiles = $state<string[]>([]);
    selectedDockerfile = $state<string | null>(null);
    selectedDockerComposeFile = $state<string | null>(null);
    detectedPort = $state<number | null>(null);
    dockerfilePorts = $state<Record<string, number | null>>({});
    detectedEnvFiles = $state<string[]>([]);
    selectedEnvFile = $state<string | null>(null);
    parsedEnvFiles = $state<Record<string, Record<string, string>>>({});
    envExampleVars = $state<Record<string, string>>({});
    envImported = $state(false);
    errors = $state<Record<string, string>>({});

    /** updatedBuildPack() */
    updatedBuildPack(): void {
        if (this.build_pack === 'nixpacks' || this.build_pack === 'railpack') {
            this.show_is_static = true;
            if (!this.isStatic) {
                this.port = 3000;
            }
        } else if (this.build_pack === 'static') {
            this.show_is_static = false;
            this.isStatic = false;
            this.port = 80;
        } else {
            this.show_is_static = false;
            this.isStatic = false;
        }
    }

    /** instantSave(): the output type. The deploy key form has no toast. */
    instantSave(withToast = true): void {
        if (this.isStatic) {
            this.port = 80;
            this.publish_directory = '/dist';
        } else {
            this.port = 3000;
            this.publish_directory = null;
        }
        if (withToast) {
            toast('success', 'Success', 'Application settings updated!');
        }
    }

    /** The answer of a scan: applyDetectionResult(), or the error toast and field errors of detectRepository(). */
    applyDetection(detection: Detection | undefined): void {
        if (!detection) {
            return;
        }
        showToast(detection.toast);
        if (detection.errors) {
            this.errors = Object.fromEntries(Object.entries(detection.errors).map(([key, messages]) => [key, messages[0]]));
        }
        if (detection.skipped) {
            return;
        }
        this.detectedDockerfiles = detection.dockerfiles;
        this.detectedDockerComposeFiles = detection.dockerComposeFiles;
        this.dockerfilePorts = detection.dockerfilePorts;
        this.selectedDockerfile = null;
        this.selectedDockerComposeFile = null;
        this.detectedPort = null;
        this.detectedEnvFiles = [];
        this.parsedEnvFiles = {};
        this.selectedEnvFile = null;
        this.envExampleVars = {};
        this.envImported = false;

        this.suggestedBuildPack = detection.suggestedBuildPack;
        if (this.suggestedBuildPack && this.suggestedBuildPack !== this.build_pack) {
            this.build_pack = this.suggestedBuildPack;
            this.updatedBuildPack();
        }
        if (detection.dockerfiles.length > 0) {
            this.selectedDockerfile = detection.dockerfiles[0];
            const port = detection.dockerfilePorts[this.selectedDockerfile] ?? null;
            this.port = port ?? 3000;
            this.detectedPort = port;
        }
        if (detection.dockerComposeFiles.length > 0) {
            this.selectedDockerComposeFile = detection.dockerComposeFiles[0];
            this.docker_compose_location = '/' + this.selectedDockerComposeFile;
        }
        const envFiles = Object.keys(detection.envFiles);
        if (envFiles.length > 0) {
            this.detectedEnvFiles = envFiles;
            this.parsedEnvFiles = detection.envFiles;
            this.selectedEnvFile = envFiles[0];
            this.envExampleVars = { ...(detection.envFiles[envFiles[0]] ?? {}) };
        }
        this.detectionFailed = detection.failed;
        this.detectionRan = true;
    }

    private static normalizePath(path: string | null): string | null {
        const trimmed = (path ?? '').trim().replace(/^\/+/, '');
        return trimmed === '' ? null : trimmed;
    }

    /**
     * selectedDockerfileLocation(): the error of ValidationPatterns::filePathRules() and filePathMessages() for the
     * location ('/' + the path), or null.
     */
    private static dockerfileLocationError(path: string | null): string | null {
        if (path === null) {
            return null;
        }
        const location = '/' + path;
        if (location.length > 255) {
            return 'The selected dockerfile field must not be greater than 255 characters.';
        }
        if (!/^\/[a-zA-Z0-9._\-/~@+]+$/.test(location)) {
            return 'The Dockerfile location must be a valid path starting with / and containing only alphanumeric characters, dots, hyphens, underscores, slashes, @, ~, and +.';
        }
        return null;
    }

    /** updatedSelectedDockerfile(): like Livewire, an invalid path shows the field error and keeps the port. */
    updatedSelectedDockerfile(): void {
        this.selectedDockerfile = RepositoryForm.normalizePath(this.selectedDockerfile);
        delete this.errors.selectedDockerfile;
        const error = RepositoryForm.dockerfileLocationError(this.selectedDockerfile);
        if (error !== null) {
            this.errors.selectedDockerfile = error;
            return;
        }
        const port = this.dockerfilePorts[this.selectedDockerfile ?? ''] ?? null;
        this.port = port ?? 3000;
        this.detectedPort = port;
    }

    /** updatedSelectedDockerComposeFile() */
    updatedSelectedDockerComposeFile(): void {
        this.selectedDockerComposeFile = RepositoryForm.normalizePath(this.selectedDockerComposeFile);
        if (this.selectedDockerComposeFile) {
            this.docker_compose_location = '/' + this.selectedDockerComposeFile;
        }
    }

    /** updatedSelectedEnvFile() */
    updatedSelectedEnvFile(): void {
        if (this.selectedEnvFile && this.parsedEnvFiles[this.selectedEnvFile]) {
            this.envExampleVars = { ...this.parsedEnvFiles[this.selectedEnvFile] };
            this.envImported = false;
        }
    }

    confirmEnvImport(): void {
        this.envImported = true;
    }

    clearEnvVars(): void {
        this.envImported = false;
        this.envExampleVars = { ...(this.parsedEnvFiles[this.selectedEnvFile ?? ''] ?? {}) };
    }

    /** The fields that every Git application submit sends. */
    payload(staticKey: 'isStatic' | 'is_static'): Record<string, unknown> {
        return {
            port: this.port,
            [staticKey]: this.isStatic,
            publish_directory: this.publish_directory,
            build_pack: this.build_pack,
            base_directory: this.base_directory,
            docker_compose_location: this.docker_compose_location,
            selectedDockerfile: this.selectedDockerfile,
            envImported: this.envImported,
            envExampleVars: this.envExampleVars,
        };
    }
}
