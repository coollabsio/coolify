import { uploadInChunks } from './chunked-upload.js';
import { copyTextToClipboard } from './clipboard.js';
import { initializeCopyButtonComponent } from './copy-button.js';
import { initializeNumberStepperComponent } from './number-stepper.js';
import { initializeRuntimeLogsComponent } from './runtime-logs.js';
import { initializeTerminalComponent } from './terminal.js';
import { parseItermColors } from './iterm-colors.js';
import { mountTrafficGlobe } from './traffic-globe.js';
import './traffic-table.js';
import { registerLivewireRequestFailureHandler } from './livewire-request-failure.js';
import { registerLivewireUpdateDedupe } from './livewire-update-dedupe.js';
import { parseSubmitAction } from './modal-confirmation.js';
import { initializeStarredMenu } from './starred-menu.js';
import { currentPageSearchItems, scrollToHashSettingsSection, scrollToSettingsSection, vulnerabilitySearchItem } from './page-globals.js';
import { chartTooltipTime, renderChartLegend, syncChartTooltips } from './charts.js';

// The canvases (Svelte, Svelte Flow) load only on pages that have one. After the
// import, each canvas mounts itself, also after later Livewire SPA navigation.
const canvases = [
    { selector: '[data-deploy-canvas]', load: () => import('./canvas/deploy/index.js').then((m) => m.initializeDeployCanvas()) },
    { selector: '[data-environment-canvas]', load: () => import('./canvas/environment/index.js').then((m) => m.initializeEnvironmentCanvas()) },
];
const loadCanvases = () => {
    for (const canvas of canvases) {
        if (!canvas.loading && document.querySelector(canvas.selector)) {
            canvas.loading = canvas.load();
        }
    }
};
if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', loadCanvases);
} else {
    loadCanvases();
}
document.addEventListener('livewire:navigated', loadCanvases);

// Used by the chart scripts of the Livewire views (server, fleet, and resource metrics, traffic analytics).
// This module runs before Livewire starts (DOMContentLoaded), so before any @script block.
window.chartTooltipTime = chartTooltipTime;
window.syncChartTooltips = syncChartTooltips;
window.renderChartLegend = renderChartLegend;

// Used by livewire/traffic/_geo.blade.php.
window.mountTrafficGlobe = mountTrafficGlobe;

// Used by the command palette (livewire/global-search.blade.php), the navbar, and the settings sidebars.
window.vulnerabilitySearchItem = vulnerabilitySearchItem;
window.scrollToSettingsSection = scrollToSettingsSection;
window.currentPageSearchItems = currentPageSearchItems;

// Used by the upload drop zones (database import, static archive) for chunked uploads to Coolify.
window.uploadInChunks = uploadInChunks;

// Used by the modal-confirmation Blade component to call its submitAction.
window.parseModalSubmitAction = parseSubmitAction;

// Used by the log viewers to copy logs that a Livewire call still loads.
window.copyTextToClipboard = copyTextToClipboard;
// The Custom theme dialog (themeControls in layouts/base.blade.php) imports iTerm2 color files with it.
window.parseItermColors = parseItermColors;

document.addEventListener('livewire:init', () => {
    registerLivewireRequestFailureHandler(window.Livewire);
    registerLivewireUpdateDedupe(window.Livewire);
});

// Livewire 3.5.19+ re-applies `x-cloak` to morphed elements during wire:navigate
// (via replaceHtmlAttributes). With `[x-cloak]{display:none}` on the app wrapper,
// this blanks the whole page on every navigation until Alpine re-processes it.
// Strip leftover x-cloak after each navigation; the initial-load FOUC guard stays.
document.addEventListener('livewire:navigated', () => {
    document.querySelectorAll('[x-cloak]').forEach((el) => el.removeAttribute('x-cloak'));
});

// Register the terminal data provider before Alpine initializes the page.
// Keeping this registration independent from the current route also makes it
// available before Alpine processes terminal markup after wire:navigate.
document.addEventListener('alpine:init', initializeTerminalComponent);
document.addEventListener('alpine:init', initializeCopyButtonComponent);
document.addEventListener('alpine:init', initializeNumberStepperComponent);
document.addEventListener('alpine:init', initializeRuntimeLogsComponent);
document.addEventListener('alpine:init', initializeStarredMenu);

/** A resource favicon loaded: show it in place of the logo. */
window.resourceLogoLoaded = function resourceLogoLoaded(img) {
  img.closest('[data-resource-logo]')?.querySelector('[data-resource-logo-image]')?.setAttribute('hidden', '');
  img.removeAttribute('hidden');
};

/** A resource logo failed to load: drop a favicon, try the fallback URL of a logo, then show the resource type icon instead. */
window.resourceLogoError = function resourceLogoError(img) {
  if (img.hasAttribute('data-resource-logo-favicon')) {
    img.remove();
    return;
  }
  if (img.dataset.fallback && img.src !== img.dataset.fallback) {
    img.src = img.dataset.fallback;
    return;
  }
  const wrapper = img.closest('[data-resource-logo]');
  wrapper?.querySelector('[data-resource-logo-image]')?.setAttribute('hidden', '');
  if (!wrapper?.querySelector('[data-resource-logo-favicon]:not([hidden])')) {
    wrapper?.querySelector('[data-resource-logo-icon]')?.removeAttribute('hidden');
  }
};

document.addEventListener('DOMContentLoaded', scrollToHashSettingsSection);
document.addEventListener('livewire:navigated', scrollToHashSettingsSection);
