import { INFRASTRUCTURE_FAILURE_STATUSES } from '../../../../livewire-request-failure.js';

/**
 * The state of the upgrade dialog: the Svelte version of Alpine.data('upgradeModal') in livewire/upgrade.blade.php,
 * with the same steps, intervals, timeouts, and messages. It polls Web\UpgradeController::status() instead of
 * $wire.getUpgradeStatus(), and /api/health while Coolify restarts.
 */
export type UpgradeStatus = { status: 'none' | 'in_progress' | 'complete' | 'error' | string; step?: number; message?: string };

/** The `upgrade` shared prop (App\Http\Middleware\HandleInertiaRequests): null unless the user is an instance admin of a self-hosted instance. */
export type UpgradeState = {
    currentVersion: string;
    latestVersion: string;
    devMode: boolean;
    updateChannel: string;
    isUpgradeAvailable: boolean;
    statusUrl: string;
    startUrl: string;
    settingsUrl: string;
};

type UpgradeWindow = Window & { coolifyUpgradeInProgress?: boolean };

export class UpgradeFlow {
    modalOpen = $state(false);
    showProgress = $state(false);
    currentStatus = $state('');
    elapsedTime = $state(0);
    currentStep = $state(0);
    upgradeComplete = $state(false);
    upgradeError = $state(false);
    successCountdown = $state(3);

    private checkHealthInterval: number | null = null;
    private checkUpgradeStatusInterval: number | null = null;
    private elapsedInterval: number | null = null;
    private simulationInterval: number | null = null;
    private countdownInterval: number | null = null;
    private healthCheckAttempts = 0;
    private healthProbePending = false;
    private healthTimeouts = 0;
    private statusRequestPending = false;
    private statusFailures = 0;
    private startTime = 0;
    private serviceDown = false;
    private instanceWentDown = false;
    private beforeUnloadHandler: ((event: BeforeUnloadEvent) => void) | null = null;

    constructor(private readonly config: () => UpgradeState) {}

    get elapsedLabel(): string {
        const minutes = Math.floor(this.elapsedTime / 60);
        const seconds = this.elapsedTime % 60;
        return `${minutes}:${seconds.toString().padStart(2, '0')}`;
    }

    simulateUpgrade(): void {
        if (!this.config().devMode) return;

        this.showProgress = true;
        this.currentStep = 1;
        this.currentStatus = '[DEV] Starting simulated upgrade...';
        this.startTimer();
        this.upgradeComplete = false;
        this.upgradeError = false;

        const steps = [
            { step: 1, status: '[DEV] Preparing upgrade environment...' },
            { step: 2, status: '[DEV] Pulling helper image...' },
            { step: 3, status: '[DEV] Pulling Coolify image...' },
            { step: 4, status: '[DEV] Restarting services...' },
        ];

        let stepIndex = 0;
        this.simulationInterval = window.setInterval(() => {
            if (stepIndex < steps.length) {
                this.currentStep = steps[stepIndex].step;
                this.currentStatus = steps[stepIndex].status;
                stepIndex++;
            } else {
                this.clear('simulationInterval');
                this.showSuccess();
            }
        }, 2000);
    }

    confirmed(): void {
        this.showProgress = true;
        this.currentStep = 1;
        this.currentStatus = 'Starting upgrade...';
        this.startTimer();
        // Coolify restarts during the upgrade, so do not show failed Livewire requests (other islands) as error pages.
        (window as UpgradeWindow).coolifyUpgradeInProgress = true;
        // Start the upgrade on the server; the status polling shows how it goes.
        fetch(this.config().startUrl, {
            method: 'POST',
            headers: {
                Accept: 'application/json',
                'X-Requested-With': 'XMLHttpRequest',
                'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
            },
        })
            .then(async (response) => {
                // A proxy error (or no answer at all, below) can be the restart of Coolify during the upgrade.
                if (response.ok || INFRASTRUCTURE_FAILURE_STATUSES.has(response.status)) {
                    return;
                }
                const body = (await response.json().catch(() => null)) as { message?: string } | null;
                this.showError(body?.message || `The upgrade could not be started (HTTP ${response.status}).`);
            })
            .catch(() => {});
        this.upgrade();
        // Prevent accidental navigation during upgrade
        this.beforeUnloadHandler = (event: BeforeUnloadEvent) => {
            event.preventDefault();
            event.returnValue = '';
        };
        window.addEventListener('beforeunload', this.beforeUnloadHandler);
    }

    reloadNow(): void {
        window.location.reload();
    }

    closeErrorModal(): void {
        this.modalOpen = false;
        this.showProgress = false;
        this.upgradeError = false;
        this.currentStatus = '';
        this.currentStep = 0;
    }

    /** Stops every timer when the button unmounts. */
    destroy(): void {
        this.stopTimers();
        this.clear('simulationInterval');
        this.clear('countdownInterval');
    }

    private startTimer(): void {
        this.startTime = Date.now();
        this.elapsedInterval = window.setInterval(() => {
            this.elapsedTime = Math.floor((Date.now() - this.startTime) / 1000);
        }, 1000);
    }

    /**
     * A request to a removed container can hang, so it times out after 15 s. Every failure rejects with a plain
     * Error, as the timed-out $wire call of the Livewire version: only a timeout of /api/health counts as one.
     */
    private async fetchUpgradeStatus(): Promise<UpgradeStatus> {
        let response: Response;
        try {
            response = await fetch(this.config().statusUrl, {
                cache: 'no-store',
                headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' },
                signal: AbortSignal.timeout(15000),
            });
        } catch {
            throw new Error('Request timed out');
        }
        if (!response.ok || !response.headers.get('content-type')?.includes('application/json')) {
            throw new Error(`Upgrade status request failed (${response.status})`);
        }
        return (await response.json()) as UpgradeStatus;
    }

    // Map backend steps (1-6) to UI steps (1-4)
    // Backend: 1=config, 2=env, 3=pull, 4=stop, 5=start, 6=complete
    // UI: 1=prepare, 2=pull images, 3=pull coolify, 4=restart
    private mapStepToUI(apiStep: number): number {
        if (apiStep <= 2) return 1;
        if (apiStep === 3) return 2;
        if (apiStep <= 5) return 3;
        return 4;
    }

    private startHealthWatch(): void {
        if (this.checkHealthInterval) {
            return;
        }
        this.checkHealthInterval = window.setInterval(() => {
            this.probeHealth();
        }, 2000);
    }

    private async probeHealth(): Promise<void> {
        if (this.healthProbePending) {
            return;
        }
        this.healthProbePending = true;
        try {
            await this.runHealthProbe();
        } finally {
            this.healthProbePending = false;
        }
    }

    private async runHealthProbe(): Promise<void> {
        if (this.upgradeComplete || this.upgradeError) {
            return;
        }
        this.healthCheckAttempts++;
        const elapsedMinutes = Math.floor((Date.now() - this.startTime) / 60000);

        try {
            const response = await fetch('/api/health', {
                cache: 'no-store',
                signal: AbortSignal.timeout(10000),
            });
            this.healthTimeouts = 0;
            if (!response.ok) {
                this.instanceWentDown = true;
                this.currentStep = 4;
                this.currentStatus = this.getReviveStatusMessage(elapsedMinutes, this.healthCheckAttempts);
                return;
            }
            if (!this.instanceWentDown && this.currentStep < 4) {
                return;
            }

            let data: UpgradeStatus;
            try {
                data = await this.fetchUpgradeStatus();
            } catch (error) {
                // The upgraded instance may not answer for the old page. A healthy response after observed
                // downtime confirms that the restart completed.
                if (this.instanceWentDown) {
                    this.showSuccess();
                    return;
                }
                throw error;
            }
            if (data.status === 'complete') {
                this.showSuccess();
            } else if (data.status === 'error') {
                this.showError(data.message ?? '');
            } else if (data.status === 'none' && this.instanceWentDown) {
                // Older target releases cannot report the new upgrade status.
                // A failed health probe followed by a healthy response proves the restart completed.
                this.showSuccess();
            } else {
                this.currentStatus = data.message ?? this.getReviveStatusMessage(elapsedMinutes, this.healthCheckAttempts);
            }
        } catch (error) {
            // A busy server can answer slowly, so one timeout does not prove that it is down.
            if ((error as Error | null)?.name === 'TimeoutError' && ++this.healthTimeouts < 2) {
                return;
            }
            console.error('Health check failed:', error);
            this.instanceWentDown = true;
            this.currentStep = 4;
            this.currentStatus = this.getReviveStatusMessage(elapsedMinutes, this.healthCheckAttempts);
        }
    }

    private getReviveStatusMessage(elapsedMinutes: number, attempts: number): string {
        if (elapsedMinutes === 0) {
            return `Waiting for Coolify to come back online... (attempt ${attempts})`;
        } else if (elapsedMinutes < 2) {
            return `Waiting for Coolify to come back online... (${elapsedMinutes} minute${elapsedMinutes !== 1 ? 's' : ''} elapsed)`;
        } else if (elapsedMinutes < 5) {
            return `Update in progress, this may take several minutes... (${elapsedMinutes} minutes elapsed)`;
        } else if (elapsedMinutes < 10) {
            return `Large updates can take 10+ minutes. Please be patient... (${elapsedMinutes} minutes elapsed)`;
        }
        return `Still updating. If this takes longer than 15 minutes, please check server logs... (${elapsedMinutes} minutes elapsed)`;
    }

    private revive(): void {
        this.currentStep = 4;
        console.log("Checking server's health...");
        this.startHealthWatch();
    }

    private clear(name: 'checkHealthInterval' | 'checkUpgradeStatusInterval' | 'elapsedInterval' | 'simulationInterval' | 'countdownInterval'): void {
        if (this[name]) {
            clearInterval(this[name]);
            this[name] = null;
        }
    }

    private stopTimers(): void {
        this.clear('checkHealthInterval');
        this.clear('checkUpgradeStatusInterval');
        this.clear('elapsedInterval');
        if (this.beforeUnloadHandler) {
            window.removeEventListener('beforeunload', this.beforeUnloadHandler);
            this.beforeUnloadHandler = null;
        }
    }

    private showSuccess(): void {
        if (this.upgradeComplete) {
            return;
        }
        this.stopTimers();

        this.upgradeComplete = true;
        this.currentStep = 5;
        this.currentStatus = `Successfully upgraded to ${this.config().latestVersion}`;
        this.successCountdown = 3;

        this.countdownInterval = window.setInterval(() => {
            this.successCountdown--;
            if (this.successCountdown <= 0) {
                this.clear('countdownInterval');
                window.location.reload();
            }
        }, 1000);
    }

    private showError(message: string): void {
        this.stopTimers();

        (window as UpgradeWindow).coolifyUpgradeInProgress = false;
        this.upgradeError = true;
        this.currentStatus = `Error: ${message}`;
    }

    private upgrade(): void {
        if (this.checkUpgradeStatusInterval) return;
        this.currentStep = 1;
        this.currentStatus = 'Starting upgrade...';
        this.serviceDown = false;
        this.instanceWentDown = false;
        this.statusFailures = 0;
        this.healthTimeouts = 0;
        this.startHealthWatch();

        this.checkUpgradeStatusInterval = window.setInterval(async () => {
            if (this.statusRequestPending) {
                return;
            }
            this.statusRequestPending = true;
            try {
                const data = await this.fetchUpgradeStatus();
                this.statusFailures = 0;
                if (data.status === 'in_progress') {
                    this.currentStep = this.mapStepToUI(data.step ?? 0);
                    this.currentStatus = data.message ?? '';
                } else if (data.status === 'complete') {
                    this.showSuccess();
                } else if (data.status === 'error') {
                    this.showError(data.message ?? '');
                } else if (data.status === 'none' && this.instanceWentDown) {
                    this.revive();
                    await this.probeHealth();
                }
            } catch {
                if (this.upgradeComplete || this.upgradeError) {
                    return;
                }
                this.statusFailures++;
                if (this.statusFailures < 3) {
                    this.currentStatus = 'Reconnecting. This is expected during an upgrade...';
                    return;
                }
                // Repeated failures usually mean the instance is restarting
                console.log('Upgrade status unavailable, switching to health check mode');
                if (!this.serviceDown) {
                    this.serviceDown = true;
                    this.instanceWentDown = true;
                    this.currentStep = 4;
                    this.currentStatus = 'Coolify is restarting with the new version...';
                    this.clear('checkUpgradeStatusInterval');
                    this.revive();
                }
            } finally {
                this.statusRequestPending = false;
            }
        }, 2000);
    }
}
